package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// QueueAction executes one operation in the specified local account's own
// worker. A coordinator always runs outside those workers, never nesting queues.
type QueueAction func(context.Context, string, string, runtime.Action) (any, error)

func coopIDs(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool)
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
			return nil, fmt.Errorf("账号 ID 格式无效")
		}
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out, nil
}

// rankedPlayers returns only numeric player IDs. A ranking never grants an
// account permission to act as someone else.
func rankedPlayers(ctx context.Context, s runtime.Session, cmd, key string) ([]string, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	data, err := call(ctx, s, cmd, nil)
	if err != nil {
		return nil, err
	}
	list, ok := data[key].([]any)
	if !ok || data["error"] != nil {
		return nil, fmt.Errorf("未取得有效的%s名单", key)
	}
	var ids []string
	for _, raw := range list {
		row, _ := raw.(map[string]any)
		id := idString(row["uid"])
		if id != "" && id != s.Account.ID && id != "0" {
			ids = append(ids, id)
		}
	}
	return coopIDs(ids)
}

func HelpWorldBeach(ctx context.Context, s runtime.Session) (any, error) {
	ids, err := rankedPlayers(ctx, s, "rank", "topRanks")
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if _, err := HelpFriendBeach(ctx, s, id); err != nil {
			return nil, fmt.Errorf("世界榜已完成 %d 人，停止：%w", i, err)
		}
	}
	return map[string]any{"completed": len(ids), "used": 5 * len(ids)}, nil
}

func HelpMeBeach(ctx context.Context, queue QueueAction, target string, helpers []string) (any, error) {
	ids, err := coopIDs(helpers)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id == target {
			continue
		}
		value, err := queue(ctx, id, "help-me-beach", func(ctx context.Context, s runtime.Session) (any, error) {
			if err := requireHelpTarget(s, target); err != nil {
				return nil, err
			}
			data, err := reportState(ctx, s, "beachItems")
			if err != nil {
				return nil, err
			}
			items, _ := data["beachItems"].(map[string]any)
			n := reportNumber(items["182"])
			if n == nil || *n < 5 {
				return nil, nil
			}
			return HelpFriendBeach(ctx, s, target)
		})
		// After an uncertain write we cannot safely try another helper.
		if err != nil {
			return nil, err
		}
		if value != nil {
			return map[string]any{"helper": id, "target": target, "used": 5}, nil
		}
	}
	return map[string]any{"used": 0, "reason": "没有可用的助手持有至少 5 把铲子"}, nil
}

type beachQuota struct {
	sent     int
	received map[string]bool
	vip      bool
}

func readBeachQuota(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "beachHelp")
	if err != nil {
		return nil, err
	}
	help, ok := data["beachHelp"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回海滩助力进度")
	}
	quota := &beachQuota{received: map[string]bool{}}
	if raw := help["shovelHelpNum"]; raw != nil {
		n := reportNumber(raw)
		if n == nil || *n < 0 {
			return nil, fmt.Errorf("铲子助力次数异常")
		}
		quota.sent = int(*n)
	}
	if raw := help["shovelHelp"]; raw != nil {
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("铲子助力记录异常")
		}
		if ids := entry["helpUids"]; ids != nil {
			list, ok := ids.([]any)
			if !ok {
				return nil, fmt.Errorf("铲子助力名单异常")
			}
			for _, v := range list {
				quota.received[idString(v)] = true
			}
		}
	}
	vip, err := call(ctx, s, "getVipEnergy", nil)
	if err != nil {
		return nil, err
	}
	quota.vip = vip["error"] == nil
	return quota, nil
}

func CollectShovels(ctx context.Context, s runtime.Session) (any, error) {
	count := 0
	for i := 0; i < 3; i++ {
		body, err := call(ctx, s, "getHelpItem", url.Values{"type": {"1"}, "index": {strconv.Itoa(i)}})
		if err != nil {
			return nil, err
		}
		if body["error"] == nil {
			count++
		}
	}
	return count, nil
}

func AllBeachHelp(ctx context.Context, queue QueueAction, accounts, outs []string) (any, error) {
	ids, err := coopIDs(accounts)
	if err != nil {
		return nil, err
	}
	external, err := coopIDs(outs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("未选择海滩参与账号")
	}
	quotas := make(map[string]*beachQuota)
	vip, helps, claimed, other := 0, 0, 0, 0
	for _, id := range ids {
		value, err := queue(ctx, id, "beach-quota", readBeachQuota)
		if err != nil {
			return nil, err
		}
		q, ok := value.(*beachQuota)
		if !ok {
			return nil, fmt.Errorf("读取海滩进度失败")
		}
		quotas[id] = q
		if q.vip {
			vip++
		}
	}
	assist := func(sender, target string) (bool, error) {
		from, to := quotas[sender], quotas[target]
		if sender == target || from.sent >= 5 || len(to.received) >= 3 || to.received[sender] {
			return false, nil
		}
		_, err := queue(ctx, sender, "beach-help", func(ctx context.Context, s runtime.Session) (any, error) {
			return BeachHelp(ctx, s, target, 43)
		})
		if err != nil {
			return false, err
		}
		from.sent++
		to.received[sender] = true
		return true, nil
	}
	for _, sender := range ids {
		for _, target := range ids {
			if quotas[sender].sent >= 5 {
				break
			}
			ok, err := assist(sender, target)
			if err != nil {
				return nil, fmt.Errorf("已助力 %d 次：%w", helps, err)
			}
			if ok {
				helps++
			}
		}
	}
	if helps > 0 {
		for _, id := range ids {
			value, err := queue(ctx, id, "collect-shovels", CollectShovels)
			if err != nil {
				return nil, err
			}
			n, _ := value.(int)
			claimed += n
		}
	}
	for _, target := range external {
		if quotas[target] != nil {
			continue
		}
		quotas[target] = &beachQuota{received: map[string]bool{}}
		for _, sender := range ids {
			if len(quotas[target].received) >= 3 {
				break
			}
			ok, err := assist(sender, target)
			if err != nil {
				return nil, fmt.Errorf("已向指定外部目标助力 %d 次：%w", other, err)
			}
			if ok {
				other++
			}
		}
	}
	return map[string]any{"helped": helps, "external": other, "claimed": claimed, "vip": vip}, nil
}

func prepareTeamBoss(ids []string, oneGroup bool) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		cannons, err := bossCannons(ctx, s)
		if err != nil {
			return nil, err
		}
		if oneGroup {
			if _, err := call(ctx, s, "getFreeBossCannon", nil); err != nil {
				return nil, err
			}
		} else if cannons < 1 {
			return nil, fmt.Errorf("队员炮弹不足")
		}
		var boss string
		if cannons >= 26 {
			boss, _, err = summonBoss(ctx, s)
		} else {
			boss, _, err = myBoss(ctx, s)
		}
		if err != nil || boss == "" {
			return boss, err
		}
		guests := make([]string, 0, len(ids))
		for _, id := range ids {
			if id != s.Account.ID {
				guests = append(guests, id)
			}
		}
		if len(guests) > 0 {
			if err := accepted(ctx, s, "inviteBoss", url.Values{"bossID": {boss}, "fuidList": {"[" + strings.Join(guests, ",") + "]"}}); err != nil {
				return nil, err
			}
		}
		if oneGroup {
			if err := pauseAction(ctx, time.Second); err != nil {
				return nil, err
			}
			if err := share(ctx, s, "1"); err != nil {
				return nil, err
			}
		}
		return boss, nil
	}
}

type coopShots struct {
	used int
	hp   float64
}

func fireCoop(boss string, eligibleOnly bool, plan ...bossShot) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if boss == "" {
			return nil, fmt.Errorf("缺少龙 ID")
		}
		if err := requireZone(s); err != nil {
			return nil, err
		}
		if eligibleOnly {
			body, err := call(ctx, s, "enterBoss", url.Values{"bossID": {boss}})
			if err != nil {
				return nil, err
			}
			current, _ := body["boss"].(map[string]any)
			hp, ok := current["leftHp"].(float64)
			if !ok || hp <= 1000 {
				return coopShots{}, nil
			}
			list, ok := body["bossAttackList"].([]any)
			if !ok {
				return nil, fmt.Errorf("未返回助战明细")
			}
			for _, raw := range list {
				row, _ := raw.(map[string]any)
				if idString(row["uid"]) == s.Account.ID && numberOf(row["damage"]) > 0 {
					return coopShots{}, nil
				}
			}
		}
		var result coopShots
		for _, shot := range plan {
			count, hp, err := fireShots(ctx, s, boss, shot)
			result.used += count
			result.hp = hp
			if err != nil {
				return nil, fmt.Errorf("该账号已发射 %d 次：%w", result.used, err)
			}
			if hp <= 0 {
				break
			}
		}
		return result, nil
	}
}

// SonAttackBoss handles exactly one configured group. The one-group variant
// runs the first four members together, then the remaining members in order.
func SonAttackBoss(ctx context.Context, queue QueueAction, ids []string, oneGroup bool) (any, error) {
	members, err := coopIDs(ids)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return nil, fmt.Errorf("未配置打龙队员")
	}
	var bosses []string
	for _, id := range members {
		value, err := queue(ctx, id, "prepare-team-boss", prepareTeamBoss(members, oneGroup))
		if err != nil {
			return nil, err
		}
		boss, _ := value.(string)
		if boss != "" && !slices.Contains(bosses, boss) {
			bosses = append(bosses, boss)
		}
		if oneGroup {
			if err := pauseAction(ctx, time.Second); err != nil {
				return nil, err
			}
		}
	}
	hit := func(id, boss string) (int, error) {
		value, err := queue(ctx, id, "team-boss-attack", fireCoop(boss, true,
			bossShot{count: 1, min: 50, max: 50}, bossShot{count: 3, min: 100, max: 100}, bossShot{count: 1, double: 1, min: 200, max: 200}))
		shots, _ := value.(coopShots)
		return shots.used, err
	}
	spent := 0
	if !oneGroup {
		for _, id := range members {
			for _, boss := range bosses {
				n, err := hit(id, boss)
				if err != nil {
					return nil, fmt.Errorf("此前队伍已使用 %d 发：%w", spent, err)
				}
				spent += n
			}
		}
	} else {
		split := min(4, len(members))
		first := true
		for phase, group := range [][]string{members[:split], members[split:]} {
			if len(group) == 0 {
				continue
			}
			for _, boss := range bosses {
				if !first {
					if err := pauseAction(ctx, 18*time.Second); err != nil {
						return nil, err
					}
				}
				first = false
				if phase == 0 {
					type result struct {
						n   int
						err error
					}
					done := make(chan result, len(group))
					for _, member := range group {
						go func() { n, err := hit(member, boss); done <- result{n, err} }()
					}
					var failure error
					for range group {
						r := <-done
						spent += r.n
						if r.err != nil {
							failure = r.err
						}
					}
					if failure != nil {
						return nil, fmt.Errorf("队伍已确认使用 %d 发：%w", spent, failure)
					}
				} else {
					for _, member := range group {
						n, err := hit(member, boss)
						if err != nil {
							return nil, err
						}
						spent += n
					}
				}
			}
		}
	}
	return map[string]any{"count": len(bosses), "spent": spent}, nil
}

func friendBoss(ctx context.Context, s runtime.Session) (any, error) {
	boss, hp, err := myBoss(ctx, s)
	if err == nil && boss == "" {
		boss, hp, err = summonBoss(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	if boss == "" || hp <= 0 {
		return nil, fmt.Errorf("未找到可助战的龙")
	}
	return boss, nil
}

func MakeFriendAttackMyBoss(ctx context.Context, queue QueueAction, owner string, accountIDs []string) (any, error) {
	ids, err := coopIDs(accountIDs)
	if err != nil {
		return nil, err
	}
	value, err := queue(ctx, owner, "boss-friends", func(ctx context.Context, s runtime.Session) (any, error) {
		return rankedPlayers(ctx, s, "friendsRank", "friends")
	})
	if err != nil {
		return nil, err
	}
	friends, _ := value.([]string)
	stock := make(map[string]int)
	var main []string
	total := 0
	for _, id := range friends {
		if !slices.Contains(ids, id) || id == owner {
			continue
		}
		count, err := queue(ctx, id, "boss-cannons", func(ctx context.Context, s runtime.Session) (any, error) {
			return bossCannons(ctx, s)
		})
		if err != nil {
			return nil, err
		}
		n, _ := count.(int)
		stock[id] = n
		total += n
		if n >= 9 && len(main) < 3 {
			main = append(main, id)
		}
	}
	if total < 30 || len(main) < 3 {
		return map[string]any{"spent": 0, "boss_cannon": total, "reason": "至少需三位各有 9 发炮弹的好友，合计至少 30 发"}, nil
	}
	value, err = queue(ctx, owner, "friend-boss", friendBoss)
	if err != nil {
		return nil, err
	}
	boss, _ := value.(string)
	spent := 0
	attack := func(id string, plan ...bossShot) (bool, error) {
		value, err := queue(ctx, id, "friend-boss-attack", fireCoop(boss, false, plan...))
		if err != nil {
			return false, err
		}
		result, ok := value.(coopShots)
		if !ok {
			return false, fmt.Errorf("助战结果异常")
		}
		stock[id] -= result.used
		spent += result.used
		return result.hp <= 0, nil
	}
	defeated := false
	for i, id := range main {
		plan := []bossShot{{count: 3, min: 100, max: 100}, {count: 6, double: 1, min: 200, max: 200}}
		if i == 2 {
			plan[1].count = 4
			plan = append(plan, bossShot{count: 2, perfect: 1, double: 1, min: 400, max: 400})
		}
		defeated, err = attack(id, plan...)
		if err != nil {
			return nil, fmt.Errorf("前序队员已使用 %d 发：%w", spent, err)
		}
		if defeated {
			break
		}
	}
	if !defeated {
		last := ""
		for _, id := range friends {
			if stock[id] <= 0 {
				continue
			}
			if last == "" {
				last = id
			}
			if stock[id] < 9 {
				last = id
				break
			}
		}
		if last != "" {
			defeated, err = attack(last, bossShot{count: 1, min: 100, max: 100})
			if err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"boss_id": boss, "spent": spent, "killed": defeated}, nil
}
