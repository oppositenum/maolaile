package account

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

// liveGame lives for one queued action. Always use the account's latest zone
// after a normal zone entry. Never replay a command after a transport error.
type liveGame struct {
	client      *game.Client
	rt          *runtime.AccountRuntime
	store       *store.AccountStore
	account     store.Account
	attempted   bool
	recoveryErr error
}

// Both manual and automatic reconnect run inside the account worker.
// Never call Directory.Reconnect recursively from a queued action.
func renewSession(ctx context.Context, db *store.AccountStore, client *game.Client, a store.Account) (store.Account, map[string]any, error) {
	if a.Password == "" {
		return a, nil, errors.New("账号没有保存密码，请重新添加该账号")
	}
	logged, err := client.Login(ctx, a.ID, a.Password)
	if err != nil {
		return a, nil, err
	}
	if logged.UID != a.ID {
		return a, nil, errors.New("重连返回的账号与当前账号不一致")
	}
	zone, err := client.Enter(ctx, logged.Token)
	if err != nil {
		return a, nil, err
	}
	if zone.UID != "" && zone.UID != a.ID {
		return a, nil, errors.New("进区账号不一致")
	}
	if zone.Nickname != "" {
		a.Name = zone.Nickname
	}
	if zone.FamilyID != "" {
		a.FamilyID = zone.FamilyID
	}
	saved, err := db.SaveSession(ctx, a.ID, a.Name, logged.Token, zone.ServerURL, zone.ZoneToken, a.FamilyID, a.Password)
	if err != nil {
		return a, nil, errors.New("重连后无法保存账号状态")
	}
	return saved, zone.State, nil
}

func (g *liveGame) reconnect(ctx context.Context) (map[string]any, error) {
	if g.attempted {
		if g.recoveryErr != nil {
			return nil, g.recoveryErr
		}
		return nil, fmt.Errorf("已自动重连一次，仍然失败：%w", game.ErrZoneExpired)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	g.attempted = true
	start := time.Now()
	turn, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	saved, state, err := renewSession(turn, g.store, g.client, g.account)
	if err != nil {
		g.recoveryErr = fmt.Errorf("区服会话已失效，自动重连一次失败：%w", err)
	} else {
		g.account = saved
		g.rt.ReplaceSession(saved)
		g.observe(state)
	}
	g.rt.RecordReconnect(start, g.recoveryErr)
	return state, g.recoveryErr
}

func (g *liveGame) enter(ctx context.Context) (map[string]any, error) {
	a := g.account
	zone, err := g.client.Enter(ctx, a.Token)
	if errors.Is(err, game.ErrZoneExpired) {
		return g.reconnect(ctx)
	}
	if err != nil {
		return nil, err
	}
	if zone.UID != "" && zone.UID != a.ID {
		return nil, errors.New("进区账号不一致")
	}
	a.ZoneToken = zone.ZoneToken
	a.ServerURL = zone.ServerURL
	if zone.FamilyID != "" {
		a.FamilyID = zone.FamilyID
	}
	if zone.Nickname != "" {
		a.Name = zone.Nickname
	}
	g.account = a
	g.observe(zone.State)
	g.rt.ReplaceSession(a)
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err = g.store.UpdateZone(persist, a); err != nil {
		return nil, err
	}
	return zone.State, nil
}
func (g *liveGame) State(ctx context.Context, fields ...string) (map[string]any, error) {
	if g.recoveryErr != nil {
		return nil, g.recoveryErr
	}
	data, err := g.client.Alive(ctx, g.account.ServerURL, g.account.ZoneToken)
	if errors.Is(err, game.ErrZoneExpired) {
		return g.enter(ctx)
	}
	if err != nil {
		return nil, err
	}
	g.observe(data)
	for _, key := range fields {
		if data[key] == nil {
			return g.enter(ctx)
		}
	}
	return data, nil
}
func (g *liveGame) Alive(ctx context.Context, _, _ string) (map[string]any, error) {
	return g.State(ctx)
}
func (g *liveGame) Call(ctx context.Context, _, _, cmd string, args url.Values) (map[string]any, error) {
	if g.recoveryErr != nil {
		return nil, g.recoveryErr
	}
	a := g.account
	body, err := g.client.Call(ctx, a.ServerURL, a.ZoneToken, cmd, args)
	if errors.Is(err, game.ErrZoneExpired) {
		if _, err = g.enter(ctx); err != nil {
			return nil, err
		}
		// The server explicitly rejected this command before processing it.
		body, err = g.client.Call(ctx, g.account.ServerURL, g.account.ZoneToken, cmd, args)
		if errors.Is(err, game.ErrZoneExpired) {
			if _, e := g.reconnect(ctx); e != nil {
				return nil, e
			}
			return nil, fmt.Errorf("区服会话已失效，已自动重连一次，原操作已停止")
		}
	}
	return body, err
}

func (g *liveGame) observe(data map[string]any) {
	if n, ok := data["bossCannon"].(float64); ok && n >= 0 {
		g.rt.ObserveCannons(int64(n))
	}
}
func (d *Directory) Cannons(id string) (int64, bool) {
	rt, ok := d.Get(id)
	if !ok {
		return 0, false
	}
	return rt.Cannons()
}
