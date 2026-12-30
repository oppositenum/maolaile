package feature

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// SingleBossAttack uses the active account only. Each eligible boss gets the
// legacy five-shot sequence once, even when its initial HP exceeds 1150.
func SingleBossAttack(ctx context.Context, session runtime.Session) (any, error) {
	cannons, err := bossCannons(ctx, session)
	if err != nil {
		return nil, err
	}
	if cannons < 5 {
		return map[string]any{"attacked": 0, "spent": 0, "reason": "炮弹不足"}, nil
	}
	bosses, err := helpBosses(ctx, session)
	if err != nil {
		return nil, err
	}
	shots := []bossShot{
		{count: 1, min: 50, max: 50, stopAt: 600},
		{count: 3, min: 100, max: 100, stopAt: 600},
		{count: 1, double: 1, min: 200, max: 200, stopAt: 600},
	}
	spent := 0
	remaining := map[string]float64{}
	for _, boss := range bosses {
		if cannons-spent < 5 {
			break
		}
		if boss.LeftHP < 1150 || !time.Now().Before(boss.Expires) {
			continue
		}
		if _, seen := remaining[boss.ID]; seen {
			continue
		}
		for _, shot := range shots {
			n, left, err := fireShots(ctx, session, boss.ID, shot)
			spent += n
			if err != nil {
				return nil, fmt.Errorf("已确认使用 %d 发炮弹：%w", spent, err)
			}
			remaining[boss.ID] = left
			if left <= shot.stopAt {
				break
			}
		}
	}
	return map[string]any{"attacked": len(remaining), "spent": spent, "remaining_hp": remaining}, nil
}

func bossCannons(ctx context.Context, session runtime.Session) (int, error) {
	if err := requireZone(session); err != nil {
		return 0, err
	}
	alive, err := reportState(ctx, session, "bossCannon")
	if err != nil {
		return 0, err
	}
	n := reportNumber(alive["bossCannon"])
	if n == nil || *n < 0 || int64(int(*n)) != *n {
		return 0, fmt.Errorf("未取得有效炮弹数量")
	}
	return int(*n), nil
}

type BossPrizeSchedule func(ctx context.Context, accountID, bossID string, due time.Time) error

// AttackHelpBossDelayed records one due time per confirmed participation.
// Neither the HTTP request nor the account worker sleeps for 23 hours.
func AttackHelpBossDelayed(schedule BossPrizeSchedule) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if schedule == nil {
			return nil, fmt.Errorf("未配置龙奖励延迟任务")
		}
		return attackHelp(ctx, session, schedule)
	}
}

// The old boss_list reserved a dragon during automatic assistance. Reserve
// only its public ID for the duration of this volley; no other account waits.
var assisting sync.Map

func assistVolley(ctx context.Context, s runtime.Session, boss helpBoss, shots []bossShot) (spent int, defeated bool, err error) {
	key := struct{ server, id string }{s.Account.ServerURL, boss.ID}
	if _, busy := assisting.LoadOrStore(key, struct{}{}); busy {
		return 0, false, nil
	}
	defer assisting.Delete(key)
	for _, shot := range shots {
		count, left, err := fireShots(ctx, s, boss.ID, shot)
		spent += count
		if err != nil {
			return spent, false, err
		}
		if left <= 0 {
			return spent, true, nil
		}
	}
	return spent, false, nil
}

func attackHelp(ctx context.Context, session runtime.Session, schedule BossPrizeSchedule) (any, error) {
	cannons, err := bossCannons(ctx, session)
	if err != nil {
		return nil, err
	}
	group := session.Account.HitBossNums
	if group <= 0 {
		group = 5
	}
	budget := cannons / group * group
	if cannons < 3 || budget == 0 {
		return map[string]any{"attacked": 0, "reason": "炮弹不足"}, nil
	}
	bosses, err := helpBosses(ctx, session)
	if err != nil {
		return nil, err
	}
	spent, killed, scheduled := 0, 0, 0
	attacked := 0
	for _, boss := range bosses {
		if spent >= budget {
			break
		}
		if !time.Now().Before(boss.Expires) {
			continue
		}
		shots, cost := helpPlan(group, boss.LeftHP)
		if len(shots) == 0 || spent+int(cost) > budget {
			continue
		}
		used, defeated, fireErr := assistVolley(ctx, session, boss, shots)
		spent += used
		if used > 0 {
			attacked++
		}
		if defeated {
			killed++
		}
		if schedule != nil && used > 0 {
			// A disconnect after an acknowledged shot must not discard the due time.
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			err := schedule(saveCtx, session.Account.ID, boss.ID, time.Now().Add(23*time.Hour))
			cancel()
			if err != nil {
				return nil, fmt.Errorf("已助战，保存龙奖励延迟任务失败：%w", err)
			}
			scheduled++
		} else if defeated {
			if err := collectOneBossPrize(ctx, session, boss.ID); err != nil {
				return nil, err
			}
		}
		if fireErr != nil {
			return nil, fmt.Errorf("已确认使用 %d 发炮弹：%w", spent, fireErr)
		}
	}
	return map[string]any{"attacked": attacked, "killed": killed, "spent": spent, "scheduled": scheduled}, nil
}

func collectOneBossPrize(ctx context.Context, session runtime.Session, bossID string) error {
	reply, err := call(ctx, session, "getBossPrize", url.Values{"bossID": {bossID}})
	if err != nil {
		return err
	}
	if bossFailed(reply) {
		return fmt.Errorf("游戏服拒绝领取龙奖励")
	}
	return nil
}

// ClaimBossPrize checks the current list first, so a manual claim or a resumed
// job after a restart does not trigger a second request for an absent prize.
func ClaimBossPrize(bossID string) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		if bossID == "" {
			return nil, fmt.Errorf("缺少龙 ID")
		}
		ids, err := bossPrizes(ctx, session)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if id != bossID {
				continue
			}
			if err := collectOneBossPrize(ctx, session, bossID); err != nil {
				return nil, err
			}
			return map[string]any{"boss_id": bossID, "claimed": true}, nil
		}
		return map[string]any{"boss_id": bossID, "claimed": false, "reason": "当前无此龙奖励"}, nil
	}
}
