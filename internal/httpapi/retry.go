package httpapi

import (
	"context"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/scheduler"
)

// Additional slots never change the original job's next full run or its
// registration in the two-phase sign round. No independent timers survive StopJob.
func checks(first, minute, last int) []int {
	var slots []int
	for h := first; h < 24; h++ {
		slots = append(slots, h*60+minute)
	}
	if last > minute {
		slots = append(slots, 23*60+last)
	}
	return slots
}

var repairSlots = map[string][]int{
	"auto-sign":    checks(0, 18, 53),
	"daily-tasks":  checks(5, 25, 54),
	"full-daily":   checks(5, 25, 54),
	"guild-daily":  append([]int{10*60 + 55}, checks(11, 44, 0)...),
	"reward-sweep": checks(1, 49, 56),
}

func (s *Server) waitWithChecks(ctx context.Context, rt *runtime.AccountRuntime, name string, progress *scheduler.Progress, due time.Time, verified *string) error {
	slots := repairSlots[name]
	for len(slots) > 0 {
		now := time.Now()
		next := now.Add(untilNext(now, slots))
		if !next.Before(due) || name == "auto-sign" && *verified == next.Format(time.DateOnly) {
			break
		}
		if err := progress.WaitUntil(ctx, next); err != nil {
			return err
		}
		if !time.Now().Before(due) {
			break
		}
		if time.Now().Format(time.DateOnly) != next.Format(time.DateOnly) {
			continue
		}
		if name == "daily-tasks" && s.jobEnabled(rt.ID(), "full-daily") {
			continue
		}
		var action runtime.Action
		switch name {
		case "auto-sign":
			action = s.serialSign(feature.RetrySign)
		case "daily-tasks", "full-daily":
			action = feature.RetryDaily
		case "guild-daily":
			action = s.runGuildDaily
			if next.Hour() == 10 {
				s.guildDaily.mu.Lock()
				enabled := slices.Contains(s.guildDaily.Plan.Types, "2")
				s.guildDaily.mu.Unlock()
				if !enabled {
					continue
				}
				action = func(c context.Context, session runtime.Session) (any, error) {
					return s.executeGuildPlan(c, session, true)
				}
			}
		case "reward-sweep":
			action = feature.RewardSweep
		}
		progress.Begin()
		deadline := time.Date(next.Year(), next.Month(), next.Day()+1, 0, 0, 0, 0, next.Location())
		if due.Before(deadline) {
			deadline = due
		}
		turn, cancel := context.WithDeadline(ctx, deadline)
		v, e := s.scheduledAction(turn, rt, name, action)
		cancel()
		issue := runtime.OutcomeError(v, e)
		progress.Finish(issue)
		if check, ok := v.(feature.SignCheck); name == "auto-sign" && issue == nil && ok && check.Complete() {
			*verified = next.Format(time.DateOnly)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return progress.WaitUntil(ctx, due)
}

func (s *Server) serialSign(action runtime.Action) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		s.signWrite.Lock()
		defer s.signWrite.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return action(ctx, session)
	}
}

// A timed-out purchase or spin cannot be safely replayed. Track command
// dispatch per attempt, even if the worker exits before receiving its reply.
type observedGame struct {
	runtime.Game
	sent *atomic.Bool
}

func (g observedGame) Call(ctx context.Context, base, token, cmd string, args url.Values) (map[string]any, error) {
	g.sent.Store(true)
	return g.Game.Call(ctx, base, token, cmd, args)
}

func trackDispatch(action runtime.Action, sent *atomic.Bool) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		s.Game = observedGame{Game: s.Game, sent: sent}
		return action(ctx, s)
	}
}

// A failure-only retry ends at the next regular run, midnight, or the
// operation's own window, whichever is earliest.
func (s *Server) retryFailure(ctx context.Context, rt *runtime.AccountRuntime, name string, progress *scheduler.Progress, due time.Time, action runtime.Action, sent *atomic.Bool, completedReset bool) {
	end := time.Date(due.Year(), due.Month(), due.Day()+1, 0, 0, 0, 0, due.Location())
	next := due.Add(untilNext(due, dailySlots[name]))
	if next.Before(end) {
		end = next
	}
	delay := 5 * time.Minute
	switch name {
	case "auto-boss-prize", "auto-online":
	case "auto-shovels":
		delay = 30 * time.Minute
	case "morning-pull", "animal-baseline", "reset-rows":
		end = due.Add(18 * time.Minute)
		if name == "reset-rows" && completedReset {
			action = feature.DoneUserPiece
		}
	case "auto-exchange-last", "auto-exchange-daily", "auto-wheel":
		if sent.Load() {
			return
		}
	default:
		return
	}
	for ctx.Err() == nil {
		target := time.Now().Add(delay)
		if !target.Before(end) || progress.WaitUntil(ctx, target) != nil || !time.Now().Before(end) {
			return
		}
		progress.Begin()
		turn, cancel := context.WithDeadline(ctx, end)
		v, e := s.scheduledAction(turn, rt, name, action)
		cancel()
		issue := runtime.OutcomeError(v, e)
		progress.Finish(issue)
		if row, ok := v.(map[string]any); name == "reset-rows" && ok && row["rows_reset"] == true {
			action = feature.DoneUserPiece
		}
		if issue == nil || sent.Load() {
			return
		}
		delay = min(delay*2, time.Hour)
	}
}
