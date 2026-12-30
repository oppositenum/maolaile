package httpapi

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Register before sleeping. All owner-scoped jobs due in the same slot must
// finish or withdraw from phase one before any of them claim milestones.
type signRounds struct {
	mu     sync.Mutex
	rounds map[int64]*signRound
}
type signRound struct {
	remaining int
	ready     chan struct{}
	mu        sync.Mutex
	following int
	signed    map[string]bool
	finished  chan struct{}
	helpErr   error
}

func (g *signRounds) join(due time.Time) (*signRound, func()) {
	key := due.Unix()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rounds == nil {
		g.rounds = make(map[int64]*signRound)
	}
	r := g.rounds[key]
	if r == nil {
		r = &signRound{ready: make(chan struct{}), finished: make(chan struct{}), signed: make(map[string]bool)}
		g.rounds[key] = r
	}
	r.remaining++
	r.mu.Lock()
	r.following++
	r.mu.Unlock()
	return r, sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		r.remaining--
		if r.remaining == 0 {
			delete(g.rounds, key)
			close(r.ready)
		}
	})
}

// Account jobs can be cancelled while waiting for their time slot or
// after signing. Neither case may leave teammates waiting for that job.
func (r *signRound) finish(ctx context.Context, s *Server, id string) {
	r.mu.Lock()
	if id != "" && ctx.Err() == nil {
		r.signed[id] = true
	}
	r.following--
	last := r.following == 0
	r.mu.Unlock()
	if !last {
		return
	}
	defer close(r.finished)
	if len(r.signed) > 0 && ctx.Err() == nil {
		r.helpErr = s.scheduledBeachHelp(ctx, r.signed)
	}
}

// Only hold a slot during a game operation. A waiting worker must not
// occupy an account queue or prevent another member from signing.
func (s *Server) scheduledAction(ctx context.Context, rt *runtime.AccountRuntime, name string, action runtime.Action) (any, error) {
	release, err := rt.ReserveScheduled(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case s.scheduledSlots <- struct{}{}:
	}
	defer func() { <-s.scheduledSlots }()
	turn, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return s.dir.Execute(turn, rt, s.client, name, action)
}

func (s *Server) scheduledSign(ctx context.Context, rt *runtime.AccountRuntime, round *signRound, arrive func(), due time.Time) (any, error) {
	var member string
	finish := sync.OnceFunc(func() { round.finish(ctx, s, member) })
	defer finish()
	s.signLock.RLock()
	defer s.signLock.RUnlock()
	first, err := s.scheduledAction(ctx, rt, "sign-start", s.serialSign(feature.BeginSign))
	arrive()
	if err != nil {
		return nil, err
	}
	start, ok := first.(feature.SignReceipt)
	if !ok {
		return nil, fmt.Errorf("缺少签到回执")
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-round.ready:
	}
	result, err := s.scheduledAction(ctx, rt, "auto-sign", func(ctx context.Context, session runtime.Session) (any, error) {
		settings, e := s.dir.Settings(ctx)
		if e != nil {
			start.Issues = append(start.Issues, "未能读取自动签到配置，跳过升级和购买")
		}
		opts := feature.SignOptions{Shop: settings["auto_sign_shop"] == "1", Upgrade: settings["auto_sign_upgrade"] == "1"}
		return opts.Finish(ctx, session, start)
	})
	if err == nil {
		member = rt.ID()
	}
	finish()
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	case <-round.finished:
	}
	if err == nil && round.helpErr != nil {
		err = fmt.Errorf("签到后互助：%w", round.helpErr)
	}
	if err == nil && due.Weekday() != time.Saturday && ctx.Err() == nil && s.jobEnabled(rt.ID(), "full-daily") {
		v, e := s.scheduledAction(ctx, rt, "full-daily", s.scheduledFullDaily)
		if issue := runtime.OutcomeError(v, e); issue != nil && err == nil && runtime.OutcomeError(result, nil) == nil {
			err = fmt.Errorf("签到后日常：%w", issue)
		}
	}
	if err == nil && ctx.Err() == nil && s.jobEnabled(rt.ID(), "auto-sign") && due.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		cfg, e := s.dir.Settings(ctx)
		if e == nil && due.Weekday() == time.Saturday && due.Hour() == 0 && cfg["auto_saturday_boss"] == "1" && cfg["active_family_id"] != "" && rt.Snapshot().FamilyID == cfg["active_family_id"] {
			_, e = s.saturdayDragon(ctx, rt.ID(), cfg)
		}
		if e == nil && cfg["auto_sign_draw"] == "1" && due.Weekday() != time.Sunday {
			v, drawErr := s.scheduledAction(ctx, rt, "auto-draw", s.scheduledDraw(true))
			e = runtime.OutcomeError(v, drawErr)
		}
		if e != nil && err == nil {
			err = fmt.Errorf("签到后联动：%w", e)
		}
	}
	return result, err
}

func (s *Server) jobEnabled(id, name string) bool {
	s.plans.Lock()
	defer s.plans.Unlock()
	return s.plans.enabled[id][name]
}
