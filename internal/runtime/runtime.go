package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/scheduler"
	"github.com/oppositenum/maolaile/internal/store"
)

// Action is one unit of work for a single account.
type Action func(ctx context.Context, session Session) (any, error)

// Game is the slice of the game client a feature may use.
type Game interface {
	State(ctx context.Context, fields ...string) (map[string]any, error)
	Call(ctx context.Context, baseURL, zoneToken, cmd string, extra url.Values) (map[string]any, error)
	Alive(ctx context.Context, baseURL, zoneToken string) (map[string]any, error)
}

// Session is the account-owned view passed into a feature. Features must not reach other accounts.
type Session struct {
	AnimalGate chan struct{}
	Account    store.Account
	Game       Game
}

// Snapshot is safe to return on the management API. It omits token and zone token.
type Snapshot struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	ServerURL  string   `json:"server_url"`
	FamilyID   string   `json:"family_id"`
	PullRows   string   `json:"pull_rows"`
	HasProxy   bool     `json:"has_proxy"`
	DrawStatus int      `json:"draw_status"`
	FollowUIDs string   `json:"follow_uids"`
	Jobs       []string `json:"jobs"`
	Queued     int      `json:"queued"`
	Busy       bool     `json:"busy"`
	LastError  string   `json:"last_error,omitempty"`
}

// AccountRuntime runs one account's actions one at a time.
type AccountRuntime struct {
	account   store.Account
	history   []Entry
	cannon    int64
	hasCannon bool

	mu        sync.Mutex
	busy      bool
	lastErr   string
	jobs      chan job
	worker    sync.WaitGroup
	closed    bool
	cancel    context.CancelFunc
	scheduler *scheduler.Scheduler
	scheduled chan struct{}
}

type job struct {
	name   string
	ctx    context.Context
	action Action
	result chan result
	game   Game
}

type result struct {
	value any
	err   error
}

func New(account store.Account) *AccountRuntime {
	rt := &AccountRuntime{
		account:   account,
		jobs:      make(chan job, 32),
		scheduler: scheduler.New(),
		scheduled: make(chan struct{}, 1),
	}
	return rt
}

// ReserveScheduled serializes admission before acquiring a shared worker.
// Waiting behind a long spin on one account must not consume a second slot.
func (rt *AccountRuntime) ReserveScheduled(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case rt.scheduled <- struct{}{}:
		return func() { <-rt.scheduled }, nil
	}
}

var ErrClosed = errors.New("account runtime closed")

// loop drains the queue and exits when idle. Enqueue and the transition
// to idle both hold mu, so only one worker can own an account at a time.
func (rt *AccountRuntime) loop() {
	rt.mu.Lock()
	for len(rt.jobs) > 0 {
		j := <-rt.jobs
		err := j.ctx.Err()
		if rt.closed {
			err = ErrClosed
		}
		if err != nil {
			j.result <- result{err: err}
			continue
		}
		ctx, cancel := context.WithCancel(j.ctx)
		rt.cancel = cancel
		session := Session{Account: rt.account, Game: j.game}
		rt.mu.Unlock()

		started := time.Now()
		value, err := run(ctx, session, j.action)
		cancel()
		issue := OutcomeError(value, err)

		rt.mu.Lock()
		rt.cancel = nil
		if j.name != "" {
			rt.appendLog(started, j.name, issue)
			if summary, ok := value.(interface{ LogDetail() string }); ok && issue == nil {
				rt.history[len(rt.history)-1].Detail = summary.LogDetail()
			}
		}
		if issue == nil {
			rt.lastErr = ""
		} else if !errors.Is(issue, context.Canceled) {
			rt.lastErr = issue.Error()
		}
		// Buffered so a canceled caller never blocks the worker.
		j.result <- result{value: value, err: err}
	}
	rt.busy = false
	rt.mu.Unlock()
}

// A panic in a feature must not terminate workers for unrelated accounts.
// Panic values can contain confidential response data. Log only their type.
func run(ctx context.Context, session Session, action Action) (value any, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			slog.Error("account action panicked", "id", session.Account.ID, "type", fmt.Sprintf("%T", cause))
			err = errors.New("账号操作异常终止")
		}
	}()
	return action(ctx, session)
}

// Close can also run inside a queued deletion. Pending actions are rejected.
func (rt *AccountRuntime) Close() {
	rt.mu.Lock()
	rt.closed = true
	if rt.cancel != nil {
		rt.cancel()
	}
	rt.scheduler.Close()
	rt.mu.Unlock()
}

// Wait joins work after Close. Call it outside the account queue.
func (rt *AccountRuntime) Wait() {
	rt.worker.Wait()
	rt.scheduler.Wait()
}

// ResetAnimals preserves session changes made during the inventory query.
func (rt *AccountRuntime) ResetAnimals(inventory string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.account.InitAnimals = inventory
	rt.account.AllAnimals = "{}"
}

// ReplaceSession updates this account's in-memory session. Call it from the account queue.
func (rt *AccountRuntime) ReplaceSession(account store.Account) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.account = account
}

// Do enqueues an action and waits for this account to finish it.
// A full queue returns an error instead of blocking the HTTP handler.
func (rt *AccountRuntime) Do(ctx context.Context, action Action) (any, error) {
	return rt.DoGame(ctx, nil, action)
}

// DoGame enqueues an action with the game client it may call.
func (rt *AccountRuntime) DoGame(ctx context.Context, game Game, action Action) (any, error) {
	return rt.DoNamed(ctx, game, "", action)
}
func (rt *AccountRuntime) DoNamed(ctx context.Context, game Game, name string, action Action) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := make(chan result, 1)
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return nil, ErrClosed
	}
	select {
	case rt.jobs <- job{name: name, ctx: ctx, action: action, result: done, game: game}:
		if !rt.busy {
			rt.busy = true
			rt.worker.Go(rt.loop)
		}
	default:
		id := rt.account.ID
		rt.mu.Unlock()
		return nil, fmt.Errorf("account %s queue is full", id)
	}
	rt.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-done:
		return res.value, res.err
	}
}

func (rt *AccountRuntime) ID() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.account.ID
}

func (rt *AccountRuntime) Token() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.account.Token
}

func (rt *AccountRuntime) Snapshot() Snapshot {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return Snapshot{
		ID:         rt.account.ID,
		Name:       rt.account.Name,
		ServerURL:  rt.account.ServerURL,
		FamilyID:   rt.account.FamilyID,
		PullRows:   rt.account.PullRows,
		HasProxy:   rt.account.ProxyAddr != "",
		DrawStatus: rt.account.DrawStatus,
		FollowUIDs: rt.account.FollowUIDs,
		Jobs:       rt.scheduler.Jobs(),
		Queued:     len(rt.jobs),
		Busy:       rt.busy,
		LastError:  rt.lastErr,
	}
}

// StartJob runs a named background job for this account only.
func (rt *AccountRuntime) StartJob(name string, job scheduler.Job) {
	rt.scheduler.Start(name, func(ctx context.Context, progress *scheduler.Progress) (err error) {
		defer func() {
			if cause := recover(); cause != nil {
				err = fmt.Errorf("定时任务 %s 异常终止", name)
				rt.mu.Lock()
				rt.lastErr = err.Error()
				rt.mu.Unlock()
				slog.Error("account job panicked", "id", rt.ID(), "job", name, "type", fmt.Sprintf("%T", cause))
			}
		}()
		return job(ctx, progress)
	})
}

// StopJob cancels one named job for this account.
func (rt *AccountRuntime) StopJob(name string) {
	rt.scheduler.Stop(name)
}

func (rt *AccountRuntime) Now() time.Time {
	return time.Now()
}

type Entry struct {
	Time     time.Time `json:"time"`
	Action   string    `json:"action"`
	OK       bool      `json:"ok"`
	Duration int64     `json:"duration_ms"`
	Detail   string    `json:"detail,omitempty"`
}

func (rt *AccountRuntime) Logs() []Entry {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]Entry{}, rt.history...)
}

func (rt *AccountRuntime) ObserveCannons(n int64) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.cannon = n
	rt.hasCannon = true
}
func (rt *AccountRuntime) Cannons() (int64, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.cannon, rt.hasCannon
}

func (rt *AccountRuntime) TaskStatuses(names []string) []scheduler.Status {
	return rt.scheduler.Statuses(names)
}

// OutcomeError keeps partial receipts available to the caller while marking
// an explicit game rejection as a failure in history and scheduled jobs.
func OutcomeError(value any, err error) error {
	if err == nil {
		if receipt, ok := value.(interface{ OutcomeError() error }); ok {
			return receipt.OutcomeError()
		}
	}
	return err
}

func (rt *AccountRuntime) appendLog(start time.Time, action string, issue error) {
	if len(rt.history) == 100 {
		copy(rt.history, rt.history[1:])
		rt.history = rt.history[:99]
	}
	entry := Entry{Time: start, Action: action, OK: issue == nil, Duration: time.Since(start).Milliseconds()}
	if issue != nil {
		switch action {
		case "guild-daily", "auto-reconnect", "pull-animals", "cancel-pull", "family-sign", "sign-start", "sign-rewards", "daily-tasks", "claim-daily-tasks", "auto-sign", "full-daily", "run-daily", "reward-sweep":
			entry.Detail = issue.Error()
		}
	}
	rt.history = append(rt.history, entry)
}

// RecordReconnect records a nested attempt without queuing another action.
func (rt *AccountRuntime) RecordReconnect(start time.Time, issue error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.appendLog(start, "auto-reconnect", issue)
}
