package httpapi

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Families exposes the legacy UI value (stored quota + 5, or zero for off).
func (s *Server) drawTarget(ctx context.Context, session runtime.Session, cfg map[string]string, task bool) (int, error) {
	target, _ := strconv.Atoi(cfg["auto_draw_target"])
	if task {
		target = 300
	}
	families, e := s.dir.Families(ctx)
	if e != nil {
		return 0, e
	}
	for _, f := range families {
		if f.ID != session.Account.FamilyID {
			continue
		}
		if f.Draw == "0" {
			return 0, nil
		}
		if f.Draw != "" {
			limit, err := strconv.Atoi(f.Draw)
			if err != nil || limit < 5 {
				return 0, fmt.Errorf("公会转盘额度异常")
			}
			if limit > 5 {
				target = limit - 5
			}
		}
		break
	}
	if target <= 0 {
		return 0, fmt.Errorf("请设置公会日摇能量或自动转盘目标")
	}
	return target, nil
}

// Extra guild and daily spins cost one point each, sharing the ordinary target.
func (s *Server) remainingSpins(ctx context.Context, session runtime.Session, cfg map[string]string, limit int) (int, error) {
	if limit == 0 || !s.jobEnabled(session.Account.ID, "auto-draw") {
		return limit, nil
	}
	target, e := s.drawTarget(ctx, session, cfg, false)
	if e != nil || target == 0 {
		return 0, e
	}
	spent, e := feature.DayDraw(ctx, session)
	if e != nil {
		return 0, e
	}
	return min(limit, max(0, target-spent)), nil
}

func (s *Server) scheduledFullDaily(ctx context.Context, session runtime.Session) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	n, e := s.remainingSpins(ctx, session, cfg, 100)
	if e != nil {
		return nil, e
	}
	return s.fullDaily(n, true, true, true)(ctx, session)
}

type drawReceipt struct {
	spent, target, drawn int
	reason               string
}

func (r drawReceipt) LogDetail() string {
	return fmt.Sprintf("今日转盘 %d/%d 点，本轮 %d 次，剩余 %d 点 %s", r.spent, r.target, r.drawn, max(0, r.target-r.spent), r.reason)
}

func (s *Server) runDraw(ctx context.Context, rt *runtime.AccountRuntime, due time.Time, action runtime.Action) (any, error) {
	end := time.Date(due.Year(), due.Month(), due.Day()+1, 0, 0, 0, 0, due.Location())
	turn, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	select {
	case <-turn.Done():
		return nil, turn.Err()
	case s.drawSlots <- struct{}{}:
	}
	defer func() { <-s.drawSlots }()
	return s.scheduledAction(turn, rt, "auto-draw", action)
}
