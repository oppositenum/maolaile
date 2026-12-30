package account

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

// Directory owns one runtime per account. Runtimes do not share queues or sessions.
type Directory struct {
	animalGates sync.Map // family ID -> channel guarding one board mutation
	store       *store.AccountStore
	mu          sync.Mutex
	runtimes    map[string]*runtime.AccountRuntime
	creating    map[string]bool
	closed      bool
	adds        sync.WaitGroup
}

func NewDirectory(accounts *store.AccountStore) *Directory {
	return &Directory{
		store:    accounts,
		runtimes: map[string]*runtime.AccountRuntime{},
		creating: map[string]bool{},
	}
}

// Load creates a runtime for every active account. Call it once at startup.
func (d *Directory) Load(ctx context.Context) error {
	accounts, err := d.store.List(ctx)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return runtime.ErrClosed
	}
	for _, account := range accounts {
		if d.runtimes[account.ID] == nil && !d.creating[account.ID] {
			d.runtimes[account.ID] = runtime.New(account)
		}
	}
	return nil
}

// Add stores a new account and starts its runtime.
func (d *Directory) Add(ctx context.Context, login, password string, client *game.Client) (runtime.Snapshot, error) {
	if d.store == nil {
		return runtime.Snapshot{}, errors.New("account store is not configured")
	}
	logged, err := client.Login(ctx, login, password)
	if err != nil {
		return runtime.Snapshot{}, err
	}
	return d.AddVerified(ctx, logged, password, client)
}

// AddVerified accepts only a successful game login obtained on the server.
// It is also used for the owner's own playable account.
func (d *Directory) AddVerified(ctx context.Context, logged game.LoginResult, password string, client *game.Client) (runtime.Snapshot, error) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return runtime.Snapshot{}, runtime.ErrClosed
	}
	d.adds.Add(1)
	d.mu.Unlock()
	defer d.adds.Done()

	if err := d.store.CheckOwner(ctx, logged.UID); err != nil {
		return runtime.Snapshot{}, err
	}
	// Login may use an alias. Reserve the canonical ID before entering
	// the zone so concurrent additions cannot create competing queues.
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return runtime.Snapshot{}, runtime.ErrClosed
	}
	if d.creating[logged.UID] {
		d.mu.Unlock()
		return runtime.Snapshot{}, errors.New("账号正在添加")
	}
	rt := d.runtimes[logged.UID]
	if rt == nil {
		d.creating[logged.UID] = true
		defer func() {
			d.mu.Lock()
			delete(d.creating, logged.UID)
			d.mu.Unlock()
		}()
	}
	d.mu.Unlock()

	save := func(ctx context.Context) (store.Account, error) {
		zone, err := client.Enter(ctx, logged.Token)
		if err != nil {
			return store.Account{}, err
		}
		if zone.UID != "" && zone.UID != logged.UID {
			return store.Account{}, errors.New("进区账号不一致")
		}
		return d.store.SaveSession(ctx, logged.UID, zone.Nickname, logged.Token, zone.ServerURL, zone.ZoneToken, zone.FamilyID, password)
	}
	if rt != nil {
		// Keep the original queue and its jobs when re-adding an account.
		return update(ctx, rt, func(ctx context.Context, _ runtime.Session) (store.Account, error) {
			return save(ctx)
		})
	}
	saved, err := save(ctx)
	if err != nil {
		return runtime.Snapshot{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return runtime.Snapshot{}, runtime.ErrClosed
	}
	rt = runtime.New(saved)
	d.runtimes[saved.ID] = rt
	return rt.Snapshot(), nil
}

// Delete serializes removal with pending updates. A failed delete leaves the
// runtime and all scheduled jobs intact.
func (d *Directory) Delete(ctx context.Context, id string) error {
	if d.store == nil {
		return errors.New("account store is not configured")
	}
	rt, ok := d.Get(id)
	if !ok {
		return ErrNotFound
	}
	_, err := rt.Do(ctx, func(ctx context.Context, _ runtime.Session) (any, error) {
		if err := d.store.Delete(ctx, id); err != nil {
			return nil, err
		}
		rt.Close()
		d.mu.Lock()
		delete(d.runtimes, id)
		d.mu.Unlock()
		return nil, nil
	})
	if err == nil {
		rt.Wait()
	}
	return err
}

// update keeps the database write and the matching session change inside
// one action, even if the initiating request stops waiting for the result.
func update(ctx context.Context, rt *runtime.AccountRuntime, save func(context.Context, runtime.Session) (store.Account, error)) (runtime.Snapshot, error) {
	_, err := rt.Do(ctx, func(ctx context.Context, session runtime.Session) (any, error) {
		saved, err := save(ctx, session)
		if err != nil {
			return nil, err
		}
		rt.ReplaceSession(saved)
		return nil, nil
	})
	if err != nil {
		return runtime.Snapshot{}, err
	}
	return rt.Snapshot(), nil
}

// Reconnect logs this account in again with its stored password and replaces only its session.
func (d *Directory) Reconnect(ctx context.Context, id string, client *game.Client) (runtime.Snapshot, error) {
	rt, ok := d.Get(id)
	if !ok {
		return runtime.Snapshot{}, ErrNotFound
	}
	if d.store == nil {
		return runtime.Snapshot{}, errors.New("account store is not configured")
	}
	return update(ctx, rt, func(ctx context.Context, session runtime.Session) (store.Account, error) {
		saved, _, err := renewSession(ctx, d.store, client, session.Account)
		return saved, err
	})
}

// SetPullRows writes one account's animal rule and refreshes its runtime.
func (d *Directory) SetPullRows(ctx context.Context, id, rows string) (runtime.Snapshot, error) {
	rt, ok := d.Get(id)
	if !ok {
		return runtime.Snapshot{}, ErrNotFound
	}
	if d.store == nil {
		return runtime.Snapshot{}, errors.New("account store is not configured")
	}
	return update(ctx, rt, func(ctx context.Context, _ runtime.Session) (store.Account, error) {
		return d.store.SetPullRows(ctx, id, rows)
	})
}

func (d *Directory) Get(id string) (*runtime.AccountRuntime, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rt, ok := d.runtimes[id]
	return rt, ok
}

func (d *Directory) all() []*runtime.AccountRuntime {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]*runtime.AccountRuntime, 0, len(d.runtimes))
	for _, rt := range d.runtimes {
		out = append(out, rt)
	}
	return out
}

func (d *Directory) List() []runtime.Snapshot {
	accounts := d.all()
	out := make([]runtime.Snapshot, 0, len(accounts))
	for _, rt := range accounts {
		out = append(out, rt.Snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Close cancels all accounts before waiting for any one of them to drain.
// Call after HTTP shutdown and before closing the database.
func (d *Directory) Close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	accounts := d.all()
	for _, rt := range accounts {
		rt.Close()
	}
	for _, rt := range accounts {
		rt.Wait()
	}
	d.adds.Wait()
}

var ErrNotFound = errors.New("account not found")

// RecordAnimals is called from the account worker. Never enqueue a nested job.
func (d *Directory) RecordAnimals(ctx context.Context, session runtime.Session) (any, error) {
	a := session.Account
	rt, ok := d.Get(a.ID)
	if !ok {
		return nil, ErrNotFound
	}
	if a.ZoneToken == "" {
		return nil, errors.New("当前账号需要重连")
	}
	state, err := session.Game.State(ctx, "animal")
	if err != nil {
		return nil, err
	}
	inventory, ok := state["animal"].(map[string]any)
	if !ok || inventory == nil {
		return nil, errors.New("未返回动物库存，保留原基线")
	}
	raw, err := json.Marshal(inventory)
	if err != nil {
		return nil, err
	}
	if err = d.store.ResetAnimals(ctx, a.ID, string(raw)); err != nil {
		return nil, err
	}
	rt.ResetAnimals(string(raw))
	return map[string]int{"recorded": len(inventory)}, nil
}

func (d *Directory) Families(ctx context.Context) ([]store.Family, error) {
	return d.store.Families(ctx)
}

func (d *Directory) SetFamilyDraw(ctx context.Context, family string, n int) error {
	if family == "" || family == "0" || n < -1 {
		return errors.New("公会或次数无效")
	}
	var members []*runtime.AccountRuntime
	for _, rt := range d.all() {
		if rt.Snapshot().FamilyID == family {
			members = append(members, rt)
		}
	}
	if len(members) == 0 {
		return ErrNotFound
	}
	if err := d.store.SetFamilyDraw(ctx, family, n); err != nil {
		return err
	}
	var failures []error
	for _, rt := range members {
		_, err := update(ctx, rt, func(ctx context.Context, s runtime.Session) (store.Account, error) {
			return d.store.SetDrawStatus(ctx, s.Account.ID, family, n >= 0)
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// ResetPullRows runs inside the account worker, after any zone refresh.
func (d *Directory) ResetPullRows(ctx context.Context, id string) error {
	rt, ok := d.Get(id)
	if !ok {
		return ErrNotFound
	}
	rows := "1,2,3,4,5,6"
	plan, err := d.AnimalPlan(ctx)
	if err != nil {
		return err
	}
	if family := rt.Snapshot().FamilyID; family != "" && slices.Contains(strings.Split(plan.ResetThree, ","), family) {
		rows = "1,2,3"
	}
	saved, err := d.store.SetPullRows(ctx, id, rows)
	if err != nil {
		return err
	}
	rt.ReplaceSession(saved)
	return nil
}
