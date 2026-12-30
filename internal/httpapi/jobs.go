package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/scheduler"
)

type plans struct {
	sync.Mutex
	path    string
	enabled map[string]map[string]bool
}

func (s *Server) RestoreJobs(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := s.guildDaily.load(dir); err != nil {
		return err
	}
	if err := s.restorePrizes(dir); err != nil {
		return err
	}
	p := &s.plans
	p.path = filepath.Join(dir, "jobs.json")
	raw, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &p.enabled); err != nil {
		return err
	}
	p.Lock()
	defer p.Unlock()
	now := time.Now()
	request := filepath.Join(dir, "catchup-"+now.Format(time.DateOnly))
	catchUp := os.Remove(request) == nil
	if catchUp {
		log.Print("开始按当日进度补跑已启用任务")
	}
	mounted := map[string]int{}
	for id, names := range p.enabled {
		rt, ok := s.dir.Get(id)
		if !ok {
			delete(p.enabled, id)
			continue
		}
		for name, on := range names {
			if action, found := s.repeatJob(name); found && on {
				s.startPlan(rt, name, action, catchUp)
				mounted[name]++
			}
		}
	}
	log.Printf("自动任务已挂载 %v", mounted)
	return p.save()
}

func (p *plans) save() error {
	if p.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(p.enabled, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

func (s *Server) setJob(rt *runtime.AccountRuntime, name string, on bool) error {
	s.plans.Lock()
	defer s.plans.Unlock()
	_, err := s.applyJobsLocked([]*runtime.AccountRuntime{rt}, map[string]bool{name: on})
	return err
}

type jobChanges struct {
	Accounts int `json:"changed_accounts"`
	Jobs     int `json:"changed_jobs"`
}

// Caller holds plans.Lock. Commit the whole patch before starting any workers.
func (s *Server) applyJobsLocked(targets []*runtime.AccountRuntime, patch map[string]bool) (jobChanges, error) {
	var counts jobChanges
	actions := make(map[string]runtime.Action)
	for name := range patch {
		action, ok := s.repeatJob(name)
		if !ok {
			return jobChanges{}, fmt.Errorf("未知任务 %s", name)
		}
		actions[name] = action
	}
	p := &s.plans
	old := p.enabled
	next := make(map[string]map[string]bool, len(old))
	maps.Copy(next, old)
	for _, rt := range targets {
		id := rt.ID()
		if current, _ := s.dir.Get(id); current != rt {
			return jobChanges{}, runtime.ErrClosed
		}
		var updated map[string]bool
		for name, on := range patch {
			if old[id][name] == on {
				continue
			}
			if updated == nil {
				updated = make(map[string]bool)
				maps.Copy(updated, old[id])
				counts.Accounts++
			}
			if on {
				updated[name] = true
			} else {
				delete(updated, name)
			}
			counts.Jobs++
		}
		if updated != nil {
			if len(updated) == 0 {
				delete(next, id)
			} else {
				next[id] = updated
			}
		}
	}
	if counts.Jobs == 0 {
		return counts, nil
	}
	p.enabled = next
	if err := p.save(); err != nil {
		p.enabled = old
		return jobChanges{}, err
	}
	for _, rt := range targets {
		for name, on := range patch {
			if old[rt.ID()][name] == on {
				continue
			}
			if on {
				s.start(rt, name, actions[name])
			} else {
				rt.StopJob(name)
			}
		}
	}
	return counts, nil
}

func (s *Server) forget(id string) {
	s.removePrize(id, "")
	p := &s.plans
	p.Lock()
	defer p.Unlock()
	delete(p.enabled, id)
	if err := p.save(); err != nil {
		log.Printf("清理账号计划失败 %v", err)
	}
}

func (s *Server) start(rt *runtime.AccountRuntime, name string, action runtime.Action) {
	s.startPlan(rt, name, action, false)
}

func (s *Server) startPlan(rt *runtime.AccountRuntime, name string, action runtime.Action, catchUp bool) {
	rt.StartJob(name, func(ctx context.Context, progress *scheduler.Progress) error {
		defer func() {
			p := &s.plans
			p.Lock()
			defer p.Unlock()
			if ctx.Err() == nil {
				delete(p.enabled[rt.ID()], name)
				if err := p.save(); err != nil {
					log.Printf("保存任务停止状态失败 %v", err)
				}
			}
		}()
		if name == "monday-mining" {
			return s.weeklyMining(ctx, rt, action, progress)
		}
		var delay time.Duration
		// Spread interval jobs on a cold start. The first turn is not a
		// catch-up batch of instantaneous game writes.
		if name == "auto-steam" || name == "auto-beach" {
			n, _ := strconv.ParseUint(rt.ID(), 10, 64)
			delay = time.Duration(30+n%600) * time.Second
		}
		var verified string
		if catchUp {
			verified = s.catchUp(ctx, rt, name, action, progress, time.Now())
		}
		for {
			now := time.Now()
			due := now.Add(delay)
			if slots := dailySlots[name]; len(slots) > 0 {
				due = now.Add(untilNext(now, slots))
			} else if name == "auto-pull" {
				// The old runner uses the next wall-clock half hour, including on restart.
				due = pullWindow(time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), (now.Minute()/30+1)*30, 0, 0, now.Location()))
			}
			var round *signRound
			var arrive func()
			if name == "auto-sign" && due.Hour() == 0 {
				round, arrive = s.signRounds.join(due)
			}
			if due.After(now) {
				if err := s.waitWithChecks(ctx, rt, name, progress, due, &verified); err != nil {
					if arrive != nil {
						arrive()
						round.finish(ctx, s, "")
					}
					return err
				}
			}
			if name == "daily-tasks" && s.jobEnabled(rt.ID(), "full-daily") {
				continue
			}
			progress.Begin()
			var sent atomic.Bool
			attempt := action
			switch name {
			case "auto-shovels":
				attempt = feature.ScheduledShovels()
			case "auto-exchange-last", "auto-exchange-daily", "auto-wheel":
				attempt = trackDispatch(action, &sent)
			}
			var value any
			var err error
			if round != nil {
				value, err = s.scheduledSign(ctx, rt, round, arrive, due)
			} else if name == "auto-sign" {
				value, err = s.scheduledAction(ctx, rt, name, s.serialSign(feature.RetrySign))
				if check, ok := value.(feature.SignCheck); err == nil && ok && check.Complete() {
					verified = due.Format(time.DateOnly)
				}
			} else if name == "auto-draw" {
				value, err = s.runDraw(ctx, rt, due, action)
			} else if name == "auto-steam" {
				value, err = s.steamRound(ctx, rt)
			} else if name == "auto-beach" {
				value, err = s.scheduledAction(ctx, rt, name, action)
			} else if name == "auto-dragon" {
				value, err = s.dragonRound(ctx, rt, due, progress)
			} else if name == "auto-pieces" {
				value, err = s.scheduledPieces(ctx, rt.ID())
			} else if name == "auto-exchange-daily" {
				value, err = s.scheduledExchange(ctx, rt, &sent)
			} else if len(dailySlots[name]) > 0 && name != "morning-pull" {
				value, err = s.scheduledAction(ctx, rt, name, attempt)
			} else {
				turn, cancel := context.WithTimeout(ctx, 10*time.Minute)
				value, err = s.dir.Execute(turn, rt, s.client, name, action)
				cancel()
			}
			issue := runtime.OutcomeError(value, err)
			progress.Finish(issue)
			if name == "auto-draw" && ctx.Err() == nil {
				if issue != nil {
					log.Print("定时转盘未完成，详见账号执行日志")
				} else if r, ok := value.(drawReceipt); ok {
					log.Printf("定时转盘 %s", r.LogDetail())
				}
			}
			if issue != nil && len(dailySlots[name]) > 0 {
				rowResult, _ := value.(map[string]any)
				s.retryFailure(ctx, rt, name, progress, due, attempt, &sent, rowResult["rows_reset"] == true)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(dailySlots[name]) > 0 {
				continue
			}
			delay = intervals[name]
			if err != nil && (name == "auto-mining" || name == "auto-beach") {
				delay = 15 * time.Minute
				continue
			}
			switch name {
			case "auto-mining":
				r, ok := value.(interface{ ContinueMining() bool })
				if !ok || !r.ContinueMining() {
					return nil
				}
			case "auto-steam":
				if box, ok := value.(feature.SteamState); ok && err == nil && box.Skipped == "" {
					delay = min(delay, max(5*time.Second, time.Until(box.Due())+time.Second))
				}
			case "auto-beach":
				if beach, ok := value.(feature.BeachResult); ok && beach.Skipped == "" {
					delay = min(delay, max(time.Minute, time.Until(beach.Next)))
				}
			}
			if delay <= 0 {
				return fmt.Errorf("未配置任务间隔 %s", name)
			}
		}
	})
}

// Times are local wall-clock minutes, sorted in execution order.
// The legacy periodic pull runner is idle on Sundays and overnight.
func pullWindow(t time.Time) time.Time {
	for {
		start := time.Date(t.Year(), t.Month(), t.Day(), 7, 0, 0, 0, t.Location())
		if t.Weekday() != time.Sunday && (t.Hour() < 23 || t.Minute() < 30) {
			if t.Before(start) {
				return start
			}
			return t
		}
		t = start.AddDate(0, 0, 1)
	}
}

func hourly(minute int) []int {
	slots := make([]int, 24)
	for hour := range slots {
		slots[hour] = hour*60 + minute
	}
	return slots
}

var dailySlots = map[string][]int{
	"morning-exchange":    {6*60 + 30},
	"monday-mining":       {6*60 + 30},
	"auto-draw":           drawSlots(),
	"auto-dragon":         {720, 1260, 1380},
	"auto-pieces":         {6*60 + 5},
	"guild-daily":         {11 * 60, 14*60 + 15, 17 * 60, 20*60 + 15, 22*60 + 50, 23*60 + 50},
	"auto-online":         hourly(33),
	"auto-shovels":        {5*60 + 5},
	"morning-pull":        {7*60 + 5},
	"reset-rows":          {6 * 60},
	"auto-exchange-daily": {13*60 + 5}, "auto-exchange-last": {23*60 + 10, 23*60 + 46},
	"full-daily":      {5*60 + 10, 10*60 + 40, 22*60 + 40},
	"reward-sweep":    {1*60 + 33, 6*60 + 33, 15*60 + 33, 23*60 + 33},
	"daily-tasks":     {5*60 + 10, 10*60 + 40, 22*60 + 40},
	"auto-wheel":      {7*60 + 35},
	"auto-sign":       {1, 2*60 + 1, 3*60 + 1},
	"auto-boss-prize": {12*60 + 5, 19*60 + 5},
	"animal-baseline": {6*60 + 30},
}

func untilNext(now time.Time, slots []int) time.Duration {
	for _, slot := range slots {
		due := time.Date(now.Year(), now.Month(), now.Day(), slot/60, slot%60, 0, 0, now.Location())
		if due.After(now) {
			return due.Sub(now)
		}
	}
	return time.Date(now.Year(), now.Month(), now.Day()+1, slots[0]/60, slots[0]%60, 0, 0, now.Location()).Sub(now)
}

var intervals = map[string]time.Duration{
	"auto-pull": 30 * time.Minute, "auto-steam": 1900 * time.Second,
	"auto-mining": time.Minute, "mining-rewards": time.Minute,
	"auto-beach": 6 * time.Hour,
}

func (s *Server) scheduledTasks(_ context.Context, session runtime.Session) (any, error) {
	rt, ok := s.dir.Get(session.Account.ID)
	if !ok {
		return nil, runtime.ErrClosed
	}
	return taskSummary(rt), nil
}

func taskSummary(rt *runtime.AccountRuntime) map[string]any {
	names := make([]string, 0, len(dailySlots)+len(intervals))
	for name := range dailySlots {
		names = append(names, name)
	}
	for name := range intervals {
		names = append(names, name)
	}
	return map[string]any{"jobs": rt.TaskStatuses(names)}
}

// A missed Monday can be recovered on startup or when enabling the job.
// Only a confirmed group rank lets the job sleep until the following Monday.
func (s *Server) weeklyMining(ctx context.Context, rt *runtime.AccountRuntime, action runtime.Action, p *scheduler.Progress) error {
	now := time.Now()
	n, _ := strconv.ParseUint(rt.ID(), 10, 64)
	due := now.Add(time.Duration(n%60) * time.Second)
	for ctx.Err() == nil {
		monday := due.AddDate(0, 0, -(int(due.Weekday())+6)%7)
		slot := dailySlots["monday-mining"][0]
		start := time.Date(monday.Year(), monday.Month(), monday.Day(), slot/60, slot%60, 0, 0, monday.Location())
		if due.Before(start) {
			due = start
		}
		if e := p.WaitUntil(ctx, due); e != nil {
			return e
		}
		p.Begin()
		v, e := s.scheduledAction(ctx, rt, "monday-mining", action)
		p.Finish(e)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now = time.Now()
		if entry, ok := v.(feature.MiningEntry); ok && e == nil {
			log.Printf("深海挖矿 第%d期 排名已确认 新报名=%t", entry.Activity, entry.Applied)
			due = start.AddDate(0, 0, 7)
		} else {
			log.Print("深海挖矿 未确认排名，稍后复查")
			due = now.Add(2 * time.Hour)
			if next := start.AddDate(0, 0, 7); due.After(next) {
				due = next
			}
		}
		if due.Before(now) {
			due = now
		}
	}
	return ctx.Err()
}
