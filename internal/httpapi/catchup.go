package httpapi

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/scheduler"
)

// Process an explicit same-day request inside the existing job. Never start
// a second worker or replay a purchase, exchange, attack, or reset.
func (s *Server) catchUp(ctx context.Context, rt *runtime.AccountRuntime, name string, action runtime.Action, p *scheduler.Progress, now time.Time) string {
	if now.Hour() < 5 {
		return ""
	}
	var offset int
	switch name {
	case "auto-draw":
		if now.Weekday() == time.Sunday {
			return ""
		}
	case "auto-sign":
		action = s.serialSign(feature.RetrySign)
	case "daily-tasks", "full-daily":
		if name == "daily-tasks" && s.jobEnabled(rt.ID(), "full-daily") {
			return ""
		}
		action = feature.RetryDaily
		offset = 10
	case "reward-sweep":
		offset = 30
	case "guild-daily":
		if now.Hour() < 11 {
			return ""
		}
		offset = 20
	case "auto-boss-prize":
		if now.Hour() < 12 {
			return ""
		}
		action = feature.ClaimBossRewards
		offset = 45
	case "auto-online":
		action = feature.CheckOnline
		offset = 15
	case "auto-pull":
		if now.Weekday() == time.Sunday || now.Hour() < 7 || now.Hour() >= 23 {
			return ""
		}
		offset = 55
	default:
		return ""
	}
	n, _ := strconv.ParseUint(rt.ID(), 10, 64)
	due := now.Add(time.Duration(offset+int(n%60)) * time.Second)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	if slots := dailySlots[name]; len(slots) > 0 {
		next := now.Add(untilNext(now, slots))
		if next.Before(due.Add(2 * time.Minute)) {
			return ""
		}
	}
	if !due.Before(end) || p.WaitUntil(ctx, due) != nil {
		return ""
	}
	turn, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	p.Begin()
	var v any
	var err error
	if name == "auto-draw" {
		v, err = s.runDraw(turn, rt, now, action)
	} else {
		v, err = s.scheduledAction(turn, rt, name, action)
	}
	issue := runtime.OutcomeError(v, err)
	p.Finish(issue)
	if r, ok := v.(drawReceipt); ok {
		log.Printf("进度复查 %s %s", name, r.LogDetail())
	} else if check, ok := v.(feature.SignCheck); ok && check.Pending {
		log.Printf("进度复查 %s 已签到，奖励待领（349）", name)
	} else if check, ok := v.(feature.SignCheck); ok && issue != nil {
		log.Printf("进度复查 %s 正常=false 公会=%t 个人=%t 三档=%t", name, check.Guild, check.Personal, check.Prizes)
	} else {
		log.Printf("进度复查 %s 正常=%t", name, issue == nil)
	}
	if check, ok := v.(feature.SignCheck); name == "auto-sign" && issue == nil && ok && check.Complete() {
		return now.Format(time.DateOnly)
	}
	return ""
}

func drawSlots() []int {
	slots := []int{5, 65, 185, 245}
	for h := 8; h < 24; h++ {
		for _, m := range []int{5, 25, 45} {
			slots = append(slots, h*60+m)
		}
	}
	return slots
}
