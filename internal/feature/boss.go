package feature

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// BetweenBossHits is the gap between boss hits.
var BetweenBossHits = 3 * time.Second

type bossShot struct {
	count, perfect, double int
	min, max               int64
	stopAt                 float64
}

// AttackHelpBoss spends this account's cannons on bosses in the help list.
func AttackHelpBoss(ctx context.Context, session runtime.Session) (any, error) {
	return attackHelp(ctx, session, nil)
}

// AttackOwnBoss summons or loads this account's boss and attacks by the given mode.
func AttackOwnBoss(ctx context.Context, session runtime.Session, mode string, invite ...string) (any, error) {
	if len(invite) > 1 {
		return nil, fmt.Errorf("只能提供一份邀请列表")
	}
	var ids string
	if len(invite) == 1 && invite[0] != "" {
		ids = invite[0]
		for _, part := range strings.Split(ids, ",") {
			id, err := strconv.ParseUint(part, 10, 64)
			if err != nil || id == 0 || strconv.FormatUint(id, 10) != part {
				return nil, fmt.Errorf("邀请列表必须是以英文逗号分隔的正整数 UID")
			}
		}
	}
	if err := requireZone(session); err != nil {
		return nil, err
	}
	base, token := session.Account.ServerURL, session.Account.ZoneToken
	if _, err := session.Game.Call(ctx, base, token, "getFreeBossCannon", nil); err != nil {
		return nil, err
	}
	cannons, err := bossCannons(ctx, session)
	if err != nil {
		return nil, err
	}
	if cannons < 1 && mode != "5000" {
		return map[string]any{"attacked": false, "reason": "炮弹不足"}, nil
	}
	bossID, hp, err := myBoss(ctx, session)
	if err != nil {
		return nil, err
	}
	if bossID == "" && (mode == "5000" || cannons >= 26) {
		buys := 0
		switch {
		case cannons < 8:
			buys = 3
		case cannons < 18:
			buys = 2
		case mode == "5000" && cannons < 28:
			buys = 1
		}
		for i := 0; i < buys; i++ {
			reply, err := call(ctx, session, "familyShop", url.Values{"id": {"2"}})
			if err != nil {
				return nil, err
			}
			if bossFailed(reply) {
				return nil, fmt.Errorf("购买炮弹失败，停止操作")
			}
		}
		bossID, hp, err = summonBoss(ctx, session)
		if err != nil {
			return nil, err
		}
	}
	if bossID == "" {
		return map[string]any{"attacked": false, "reason": "没有龙"}, nil
	}
	if mode != "5000" && ids != "" {
		if _, err := call(ctx, session, "inviteBoss", url.Values{"bossID": {bossID}, "fuidList": {"[" + ids + "]"}}); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		if _, err := session.Game.Call(ctx, base, token, "addDayTaskShareCnt", nil); err != nil {
			return nil, err
		}
		if _, err := session.Game.Call(ctx, base, token, "getSharePrize", url.Values{"noEnergy": {"1"}}); err != nil {
			return nil, err
		}
	}
	shots := 0
	initial := hp
	for _, shot := range ownPlan(mode, hp) {
		count, left, err := fireShots(ctx, session, bossID, shot)
		shots += count
		if err != nil {
			return nil, fmt.Errorf("已确认发射 %d 发炮弹：%w", shots, err)
		}
		hp = left
		if left <= shot.stopAt {
			break
		}
	}
	return map[string]any{"attacked": shots > 0, "boss_id": bossID, "hp": hp, "initial_hp": initial, "shots": shots}, nil
}

// ClaimBossRewards collects only prizes listed for this account.
func ClaimBossRewards(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	ids, err := bossPrizes(ctx, session)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if i > 0 {
			if err := pauseAction(ctx, 500*time.Millisecond); err != nil {
				return nil, err
			}
		}
		if err := collectOneBossPrize(ctx, session, id); err != nil {
			return nil, fmt.Errorf("已领取 %d 份龙奖励：%w", i, err)
		}
	}
	return map[string]any{"claimed": len(ids)}, nil
}

func helpPlan(group int, hp float64) ([]bossShot, float64) {
	switch {
	case hp <= 600 && hp >= 500:
		if group == 3 {
			return []bossShot{{count: 3, double: 1, min: 200, max: 200}}, 3
		}
		if group == 4 {
			return []bossShot{{count: 4, double: 1, min: 150, max: 150}}, 4
		}
		return []bossShot{{count: 3, min: 100, max: 100}, {count: 2, double: 1, min: 200, max: 200}}, 5
	case hp == 601:
		return []bossShot{{count: 1, double: 1, min: 1, max: 1}}, 1
	case hp <= 1000 && hp > 600:
		return []bossShot{{count: 3, double: 1, min: 200, max: 200}, {count: 1, perfect: 1, double: 1, min: 400, max: 400}}, 4
	case hp == 450:
		return []bossShot{{count: 3, double: 1, min: 150, max: 150}}, 3
	case hp == 400:
		return []bossShot{{count: 2, double: 1, min: 200, max: 200}}, 2
	case hp == 300:
		return []bossShot{{count: 2, double: 1, min: 150, max: 150}}, 2
	case hp == 200 || hp == 150:
		return []bossShot{{count: 1, double: 1, min: 200, max: 200}}, 1
	default:
		return nil, 0
	}
}

func ownPlan(mode string, hp float64) []bossShot {
	if hp <= 0 {
		return nil
	}
	if mode != "4400" && mode != "5000" {
		if hp <= 800 {
			return nil
		}
		return []bossShot{
			{count: 3, min: 95, max: 100, stopAt: 800},
			{count: 6, double: 1, min: 195, max: 200, stopAt: 800},
			{count: 3, min: 95, max: 100, stopAt: 800},
			{count: 6, double: 1, min: 195, max: 200, stopAt: 800},
			{count: 3, min: 95, max: 100, stopAt: 800},
			{count: 5, double: 1, min: 195, max: 200, stopAt: 800},
		}
	}
	// Every legacy HP branch is a suffix of the same full-health sequence.
	// The 4400 sequence ends at 600 HP. Both modes stop regular hits at 800.
	plan := []bossShot{
		{count: 3, min: 100, max: 100, stopAt: 800},
		{count: 6, double: 1, min: 200, max: 200, stopAt: 800},
		{count: 3, min: 100, max: 100, stopAt: 800},
		{count: 6, double: 1, min: 200, max: 200, stopAt: 800},
		{count: 3, min: 100, max: 100, stopAt: 800},
		{count: 4, double: 1, min: 200, max: 200, stopAt: 800},
		{count: 3, perfect: 1, double: 1, min: 300, max: 300},
	}
	if mode == "4400" {
		plan[len(plan)-1].count = 1
		plan[len(plan)-1].stopAt = 800
	}
	left := 5000.0
	for i, p := range plan {
		for j := 0; j < p.count; j++ {
			if left == hp {
				plan[i].count -= j
				return plan[i:]
			}
			left -= float64(p.min)
		}
	}
	return nil
}

func fireShots(ctx context.Context, session runtime.Session, bossID string, shot bossShot) (int, float64, error) {
	var left float64
	for i := 0; i < shot.count; i++ {
		if err := waitBoss(ctx); err != nil {
			return i, left, err
		}
		damage := shot.min
		if shot.max > shot.min {
			damage += rand.Int63n(shot.max - shot.min + 1)
		}
		body, err := call(ctx, session, "attackBoss", url.Values{
			"bossID": {bossID}, "damage": {strconv.FormatInt(damage, 10)},
			"isPerfect": {strconv.Itoa(shot.perfect)}, "isDouble": {strconv.Itoa(shot.double)},
		})
		if err != nil {
			return i, left, err
		}
		if bossFailed(body) {
			return i, left, fmt.Errorf("游戏服拒绝发射，停止操作")
		}
		boss, _ := body["boss"].(map[string]any)
		if boss["id"] != nil && bossIdentifier(boss["id"]) != bossID {
			return i, left, fmt.Errorf("返回的龙编号不符，停止发射")
		}
		hp := reportNumber(boss["leftHp"])
		if hp == nil {
			return i, left, fmt.Errorf("未收到龙剩余血量，停止发射")
		}
		left = float64(*hp)
		if left <= shot.stopAt {
			return i + 1, left, nil
		}
	}
	return shot.count, left, nil
}

func bossFailed(reply map[string]any) bool {
	return reply == nil || (reply["error"] != nil && reply["error"] != float64(0))
}

func parseOwnBoss(boss map[string]any) (string, float64, error) {
	id := bossIdentifier(boss["id"])
	hp := reportNumber(boss["leftHp"])
	if id == "" || hp == nil {
		return "", 0, fmt.Errorf("龙编号或剩余血量不完整")
	}
	return id, float64(*hp), nil
}

func myBoss(ctx context.Context, session runtime.Session) (string, float64, error) {
	body, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "getMyBoss", nil)
	if err != nil {
		return "", 0, err
	}
	if bossFailed(body) {
		return "", 0, fmt.Errorf("无法读取当前龙状态")
	}
	boss, _ := body["boss"].(map[string]any)
	if boss == nil && body["boss"] != nil {
		return "", 0, fmt.Errorf("当前龙数据格式异常")
	}
	if boss == nil {
		return "", 0, nil
	}
	return parseOwnBoss(boss)
}

func summonBoss(ctx context.Context, session runtime.Session) (string, float64, error) {
	body, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "summonBoss", nil)
	if err != nil {
		return "", 0, err
	}
	boss, _ := body["boss"].(map[string]any)
	if boss == nil || bossFailed(body) {
		return myBoss(ctx, session)
	}
	return parseOwnBoss(boss)
}

func waitBoss(ctx context.Context) error {
	timer := time.NewTimer(BetweenBossHits)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
