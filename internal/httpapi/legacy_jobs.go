package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/scheduler"
)

func (s *Server) pieces(ctx context.Context, id string, limit int, cfg map[string]string) (any, error) {
	s.pieceLock.Lock()
	defer s.pieceLock.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	live, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if cfg["piece_donors"] != live["piece_donors"] || cfg["piece_limit"] != live["piece_limit"] {
		return nil, fmt.Errorf("补片配置已变化，停止操作")
	}
	ids := strings.Split(cfg["piece_donors"], ",")
	for _, donor := range ids {
		if _, ok := s.dir.Get(donor); !ok {
			return nil, fmt.Errorf("请配置当前主号下的拼图供料名单")
		}
	}
	return feature.PieceTransfer(ctx, s.queue, id, ids, limit)
}

// All coordinators run outside account workers.
func (s *Server) scheduledExchange(ctx context.Context, rt *runtime.AccountRuntime, sent *atomic.Bool) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if cfg["auto_material_exchange"] == "1" && (cfg["active_name"] == "海滩活动" || cfg["active_name"] == "汤圆活动") {
		sent.Store(true)
		return s.materialExchange(ctx, rt.ID(), cfg)
	}
	return s.scheduledAction(ctx, rt, "auto-exchange-daily", trackDispatch(feature.ProcExchangeDaily(cfg), sent))
}

func (s *Server) scheduledPieces(ctx context.Context, id string) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	maxPieces, _ := strconv.Atoi(cfg["piece_limit"])
	return s.pieces(ctx, id, maxPieces, cfg)
}

func (s *Server) scheduledDraw(task bool) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if time.Now().Weekday() == time.Sunday {
			return map[string]any{"reason": "周日暂停转盘"}, nil
		}
		cfg, e := s.dir.Settings(ctx)
		if e != nil {
			return nil, e
		}
		target, e := s.drawTarget(ctx, session, cfg, task)
		if e != nil {
			return nil, e
		}
		if target == 0 {
			return map[string]any{"reason": "公会转盘已关闭"}, nil
		}
		opts := feature.DrawOptions{UpgradePets: cfg["auto_pet_upgrade"] == "1", HelpBox: cfg["auto_box_help"] == "1", EnergyTarget: target, DrawPet: cfg["auto_pet_draw"] == "1", ActivatePets: cfg["auto_pet_active"] == "1"}
		mode, multi := "0", 5
		if task {
			mode, multi = "1", 1
		}
		v, e := s.afterDraw(opts.Draw(100, multi, 0, mode, cfg["auto_draw_events"] == "1"))(ctx, session)
		if task || e != nil {
			return v, e
		}
		result, ok := v.(map[string]any)
		if !ok {
			return v, fmt.Errorf("转盘回执缺失")
		}
		drawn, _ := result["drawn"].(int)
		reason, _ := result["reason"].(string)
		spent, ok := result["day_draw"].(int)
		if !ok {
			spent, e = feature.DayDraw(ctx, session)
			if e != nil {
				return v, e
			}
		}
		return drawReceipt{spent, target, drawn, reason}, nil
	}
}

// Keep the inter-phase wait outside the account and global worker slots.
func (s *Server) dragonRound(ctx context.Context, rt *runtime.AccountRuntime, due time.Time, progress *scheduler.Progress) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	late := cfg["auto_boss_late"] == "1"
	if (due.Hour() == 12) == late {
		return map[string]any{"reason": "非设定打龙时段"}, nil
	}
	priority := true
	if cfg["auto_boss_priority"] == "1" {
		plan, err := s.dir.AnimalPlan(ctx)
		if err != nil {
			return nil, err
		}
		priority = slices.Contains(strings.Split(plan.Priority, ","), rt.ID())
	}
	var v any
	if priority {
		v, e = s.scheduledAction(ctx, rt, "auto-dragon", ownDragon)
	}
	if e != nil {
		return v, e
	}
	progress.Finish(nil)
	if e = progress.WaitUntil(ctx, time.Now().Add(450*time.Second)); e != nil {
		return nil, e
	}
	progress.Begin()
	if !s.jobEnabled(rt.ID(), "auto-dragon") || due.Format(time.DateOnly) != time.Now().Format(time.DateOnly) {
		return nil, fmt.Errorf("本轮打龙已停止")
	}
	live, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if live["auto_boss_late"] != cfg["auto_boss_late"] {
		return nil, fmt.Errorf("打龙时段已改变")
	}
	if !priority {
		if _, e = s.scheduledAction(ctx, rt, "auto-dragon", ownDragon); e != nil {
			return nil, e
		}
	}
	if priority && live["auto_boss_single"] == "1" {
		if _, e = s.scheduledAction(ctx, rt, "auto-dragon", feature.SingleBossAttack); e != nil {
			return nil, e
		}
	}
	return s.scheduledAction(ctx, rt, "auto-dragon", feature.AttackHelpBossDelayed(s.schedulePrize))
}

func ownDragon(ctx context.Context, session runtime.Session) (any, error) {
	if session.Account.HitBossNums >= 6 {
		return nil, nil
	}
	return feature.AttackOwnBoss(ctx, session, "4400")
}

func (s *Server) saturdayDragon(ctx context.Context, id string, cfg map[string]string) (any, error) {
	if cfg["active_family_id"] == "" || cfg["boss_helpers"] == "" {
		return nil, fmt.Errorf("请设置活动公会和周六打龙助手")
	}
	rt, ok := s.dir.Get(id)
	if !ok || rt.Snapshot().FamilyID != cfg["active_family_id"] {
		return nil, fmt.Errorf("账号不属于设定公会")
	}
	ids := strings.Split(cfg["boss_helpers"], ",")
	for _, uid := range ids {
		if _, ok := s.dir.Get(uid); !ok {
			return nil, fmt.Errorf("助手名单包含未绑定账号")
		}
	}
	s.combatLock.Lock()
	defer s.combatLock.Unlock()
	live, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if live["auto_saturday_boss"] != "1" || live["active_family_id"] != cfg["active_family_id"] || live["boss_helpers"] != cfg["boss_helpers"] || time.Now().Weekday() != time.Saturday {
		return nil, fmt.Errorf("周六打龙配置或日期已变化")
	}
	return feature.MakeFriendAttackMyBoss(ctx, s.queue, id, ids)
}

func (s *Server) steamRound(ctx context.Context, rt *runtime.AccountRuntime) (any, error) {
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
	turn, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cfg, e := s.dir.Settings(turn)
	if e != nil {
		return nil, e
	}
	return feature.SteamRound(turn, s.queue, rt.ID(), rt.ID() == s.dir.OwnerID(), cfg["auto_steam_help"] == "1", func(id string) bool { _, ok := s.dir.Get(id); return ok })
}
func (s *Server) onlineRound(ctx context.Context, session runtime.Session) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if cfg["auto_online_pet"] == "1" {
		return feature.OnlineCompanion(ctx, session)
	}
	return feature.CheckOnline(ctx, session)
}
func (s *Server) bossPrizes(ctx context.Context, session runtime.Session) (any, error) {
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	if (time.Now().Hour() == 12) == (cfg["auto_boss_late"] == "1") {
		return nil, nil
	}
	result, e := feature.ClaimBossRewards(ctx, session)
	if e == nil && cfg["auto_mining_after_prize"] == "1" {
		_, e = feature.ClaimMiningRewards(ctx, session)
	}
	return result, e
}
