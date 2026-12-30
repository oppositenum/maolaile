package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/store"
)

// Each owner gets an independent directory, router, activity clock, and
// persisted plans. There is no handler backed by an unrestricted directory.
type workspace struct {
	dir    *account.Directory
	routes http.Handler
}

type Portal struct {
	root     *store.AccountStore
	client   *game.Client
	runDir   string
	mu       sync.Mutex
	spaces   map[string]*workspace
	ctx      context.Context
	cancel   context.CancelFunc
	clocks   sync.WaitGroup
	sessions sessionStore
}

func OpenPortal(root *store.AccountStore, client *game.Client, runDir string) (*Portal, error) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Portal{root: root, client: client, runDir: runDir, spaces: make(map[string]*workspace), ctx: ctx, cancel: cancel}
	load, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	owners, err := root.Owners(load)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("读取主账号失败，请检查归属迁移: %w", err)
	}
	for _, id := range owners {
		if _, err = p.open(load, id, nil, ""); err != nil {
			p.Close()
			return nil, err
		}
	}
	p.clocks.Go(func() { p.sessions.clean(ctx) })
	return p, nil
}

func (p *Portal) open(ctx context.Context, id string, login *game.LoginResult, password string) (*workspace, error) {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
		return nil, errors.New("游戏账号编号无效")
	}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, p.ctx.Err()
	}
	if existing := p.spaces[id]; existing != nil {
		p.mu.Unlock()
		if login != nil {
			if _, err := existing.dir.AddVerified(ctx, *login, password, p.client); err != nil {
				return nil, err
			}
		}
		return existing, nil
	}
	defer p.mu.Unlock()
	scoped := p.root.ForOwner(id)
	if err := scoped.CheckOwner(ctx, id); err != nil {
		return nil, err
	}
	dir := account.NewDirectory(scoped)
	ready := false
	defer func() {
		if !ready {
			dir.Close()
		}
	}()
	if err := dir.Load(ctx); err != nil {
		return nil, err
	}
	if login != nil {
		if _, err := dir.AddVerified(ctx, *login, password, p.client); err != nil {
			return nil, err
		}
	}
	if _, ok := dir.Get(id); !ok {
		return nil, errors.New("存在缺失或未启用的主账号，请检查归属迁移")
	}
	api := newServer(dir, p.client)
	if err := api.RestoreJobs(filepath.Join(p.runDir, "owners", id)); err != nil {
		return nil, err
	}
	w := &workspace{dir: dir, routes: api.routes()}
	p.spaces[id] = w
	ready = true
	p.clocks.Go(func() { dir.RunActivityClock(p.ctx) })
	p.clocks.Go(func() { api.animalClock(p.ctx) })
	p.clocks.Go(func() { api.beachClock(p.ctx) })
	return w, nil
}

func (p *Portal) Close() {
	p.mu.Lock()
	p.cancel()
	p.mu.Unlock()
	p.clocks.Wait()
	for _, w := range p.spaces {
		w.dir.Close()
	}
}
