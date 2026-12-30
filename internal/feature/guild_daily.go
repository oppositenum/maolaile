package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// DoGuildObjective performs one explicitly selected step. Its note describes
// the action, never completion. Only the subsequent guild report can prove it.
func DoGuildObjective(ctx context.Context, s runtime.Session, id string, reserve func() (bool, error)) (string, error) {
	if err := requireZone(s); err != nil {
		return "", err
	}
	step := func(cmd string, args url.Values, note string) (string, error) {
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		if _, err := islandCall(ctx, s, cmd, args); err != nil {
			return "", err
		}
		return note, nil
	}
	switch id {
	case "1":
		data, err := reportState(ctx, s, "star")
		if err != nil {
			return "", err
		}
		star := reportNumber(data["star"])
		if star == nil || *star < 0 {
			return "", fmt.Errorf("未取得有效星数")
		}
		if *star%10 == 1 || *star%10 == 6 {
			return "星数尾数为 1 或 6，跳过建造，等待护盾防御", nil
		}
		return step("buildUp", url.Values{"id": {"1"}}, "已提交 1 号建筑升级，仍需护盾防御")
	case "2":
		return step("getFreeEnergy", nil, "已请求领取免费能量")
	case "3":
		return step("familyChat", url.Values{"content": {"Hi"}}, "已提交公会发言 Hi")
	case "4":
		return step("autoFriendEnergy", nil, "已请求收取好友能量")
	case "9":
		boss, hp, err := myBoss(ctx, s)
		if err != nil {
			return "", err
		}
		if boss == "" || hp <= 0 {
			return "没有存活的自召龙，未召唤", nil
		}
		stock, err := bossCannons(ctx, s)
		if err != nil {
			return "", err
		}
		if stock == 0 {
			return "没有可用炮弹", nil
		}
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		_, left, err := fireShots(ctx, s, boss, bossShot{count: 1, min: 95, max: 100})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("自召龙发射普通炮 1 发，剩余血量 %.0f", left), nil
	case "11":
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		if _, err := RefreshCandy(ctx, s); err != nil {
			return "", err
		}
		return "已提交糖果树重置", nil
	case "12":
		// The legacy refresh button used enterGoldMine on the owner's
		// own island with type 1. Require a time machine before refreshing.
		state, err := reportState(ctx, s, "timeMachine")
		if err != nil {
			return "", err
		}
		stock := reportNumber(state["timeMachine"])
		if stock == nil || *stock < 0 {
			return "", fmt.Errorf("未取得时光机库存，未刷新")
		}
		if *stock == 0 {
			return "没有可用时光机，未刷新", nil
		}
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		if _, err := RefreshBoxes(ctx, s); err != nil {
			return "", err
		}
		return "已提交本人小岛宝箱刷新，请核对时光机任务进度", nil
	case "13":
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		value, err := HitOwnCandy(ctx, s, 1)
		if err != nil {
			return "", err
		}
		result := value.(map[string]any)
		return fmt.Sprintf("自己的糖果树尝试 %v 次，命中 %v 次", result["tries"], result["hits"]), nil
	case "14":
		_, ids, err := enterMine(ctx, s, s.Account.ID, "0")
		if err != nil {
			return "", err
		}
		if len(ids) == 0 {
			return "自己的小岛没有可夹宝箱，未刷新", nil
		}
		if err := islandPause(ctx, BetweenFish); err != nil {
			return "", err
		}
		if ok, e := reserve(); e != nil || !ok {
			return "", e
		}
		hit, tried, err := fishOne(ctx, s, s.Account.ID, ids[0])
		if err != nil {
			return "", err
		}
		if !tried {
			return "", fmt.Errorf("夹取未返回道具回执，已停止")
		}
		if hit {
			return "自己的小岛夹到 1 个宝石", nil
		}
		return "自己的小岛尝试夹取 1 次，未获得宝石", nil
	case "15":
		return step("addDayTaskShareCnt", nil, "已提交 1 次游戏内分享计数")
	default:
		return "", fmt.Errorf("未支持的单项公会任务 %s", id)
	}
}

// DoGuildSpins uses one shared budget across guild objectives 5, 6, 7 and
// 8. The regular Draw action would also collect energy, change companions,
// claim bonuses and run other daily actions, none of which are selected here.
func DoGuildSpins(ctx context.Context, s runtime.Session, attack, steal bool, limit int, types []string) (string, error) {
	if err := requireZone(s); err != nil {
		return "", err
	}
	if limit <= 0 {
		return "", fmt.Errorf("公会任务转盘次数必须为正数")
	}
	drawn, attacks, steals := 0, 0, 0
	done := func(note string, err error) (string, error) {
		summary := fmt.Sprintf("已摇 %d 次，攻击 %d 次，偷取 %d 次", drawn, attacks, steals)
		if note != "" {
			summary += "，" + note
		}
		if err != nil {
			return summary, fmt.Errorf("%s：%w", summary, err)
		}
		return summary, nil
	}
	for drawn < limit {
		if drawn > 0 {
			if err := islandPause(ctx, 2100*time.Millisecond); err != nil {
				return done("", err)
			}
		}
		body, err := islandCall(ctx, s, "draw", url.Values{"drawMulti": {"1"}})
		if err != nil {
			return done("", err)
		}
		id, err := strconv.Atoi(idString(body["id"]))
		if err != nil || id <= 0 {
			return done("", fmt.Errorf("未取得有效转盘结果，已停止"))
		}
		drawn++
		switch id {
		case 3:
			if !attack {
				return done("未选择攻击，请进游戏处理攻击事件", nil)
			}
			target, err := taskTarget(ctx, s)
			if err != nil {
				return done("请进游戏处理攻击事件", err)
			}
			if target == nil || target.Get("type") == "5" {
				return done("没有合适的仇人目标，请进游戏处理攻击事件", nil)
			}
			// Wanted targets may also be friends. An explicit objective
			// selection does not authorize attacking an unverified friend.
			visit, err := islandCall(ctx, s, "visitIsland", url.Values{"targetUid": {target.Get("targetUid")}})
			if err != nil {
				return done("请进游戏处理攻击事件", err)
			}
			if f := idString(visit["isFriend"]); f != "0" && f != "false" {
				return done("目标是好友或好友状态未确认，请进游戏处理攻击事件", nil)
			}
			// No fallback to the random island or friend attack on rejection.
			if err := islandPause(ctx, time.Second); err != nil {
				return done("", err)
			}
			reply, err := islandCall(ctx, s, "attack", target)
			if err != nil {
				return done("请进游戏处理攻击事件", err)
			}
			if reply["addGold"] == nil {
				return done("", fmt.Errorf("攻击回执不明确，请进游戏核对"))
			}
			attacks++
			if reply["attackData"] != nil {
				return done("还有连续攻击事件，请进游戏处理", nil)
			}
		case 10:
			if !steal {
				return done("未选择偷取，请进游戏处理偷取事件", nil)
			}
			if _, err := resolveDrawEvent(ctx, s, id, body, false); err != nil {
				return done("请进游戏处理偷取事件", err)
			}
			steals++
		}
		if drawn < limit {
			current, e := ReadGuildProgress(ctx, s)
			if e != nil {
				return done("进度未确认，停止转盘", e)
			}
			more := false
			attack, steal = false, false
			for _, item := range current.Items {
				if !item.Claimed && !item.ready() && slices.Contains(types, item.ID) && slices.Contains([]string{"5", "6", "7", "8"}, item.ID) {
					more = true
					attack = attack || item.ID == "6"
					steal = steal || item.ID == "8"
				}
			}
			if !more {
				return done("已达标", nil)
			}
		}
		if energy := reportNumber(body["energy"]); energy != nil && *energy <= 0 {
			return done("能量已用完", nil)
		}
	}
	return done("", nil)
}
