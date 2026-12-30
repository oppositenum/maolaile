package feature

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// These actions receive a per-run snapshot of the legacy config. An account
// can report missing items, but only a donor's queue may send another item.
func ProcExchangeDaily(config map[string]string) runtime.Action {
	cfg := maps.Clone(config)
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if err := requireZone(s); err != nil {
			return nil, err
		}
		day := time.Now().Weekday()
		activity := cfg["active_name"]
		out := map[string]any{"activity": activity}
		if cfg["active_name2"] == "小岛寻宝" && s.Account.FamilyID != "" && cfg["active_family_id"] == s.Account.FamilyID {
			state, err := islandState(ctx, s, "gemList")
			if err != nil {
				return nil, err
			}
			gems, ok := state["gemList"].(map[string]any)
			if ok {
				least := -1
				for i := 30; i >= 25; i-- {
					id := strconv.Itoa(i)
					count, err := eventItem(gems, id)
					if err != nil {
						return nil, err
					}
					if least < 0 || count < least {
						out["needed_gem"] = id
						least = count
					}
				}
			}
		}
		switch activity {
		case "骰子活动":
			for _, id := range strings.Split(cfg["throw_dice_familys"], ",") {
				if s.Account.FamilyID == "" || s.Account.FamilyID == "0" || strings.TrimSpace(id) != s.Account.FamilyID {
					continue
				}
				dice, err := rollDice(ctx, s, 50)
				if err != nil {
					return nil, err
				}
				maps.Copy(dice, out)
				return dice, nil
			}
			out["reason"] = "当前公会不在骰子名单中"
		case "海滩活动", "汤圆活动":
			key := "daily_beach_energy"
			if activity == "汤圆活动" {
				key = "daily_steam_energy"
			}
			target, err := strconv.Atoi(strings.TrimSpace(cfg[key]))
			if err != nil || target < 0 {
				return nil, fmt.Errorf("请设置非负整数 %s", key)
			}
			if day == time.Sunday {
				out["reason"] = "星期日暂停日常兑换"
				return out, nil
			}
			if target == 0 {
				out["reason"] = "兑换目标为零"
				return out, nil
			}
			var result map[string]any
			if activity == "海滩活动" {
				result, err = redeemBeach(ctx, s, target)
			} else {
				result, err = redeemRice(ctx, s, target)
			}
			if err != nil {
				return nil, err
			}
			maps.Copy(out, result)
		default:
			out["reason"] = "当前活动无需执行日常兑换"
		}
		return out, nil
	}
}

// tryEvent distinguishes a rejected tier (advance) from an indeterminate
// network result (never repeat an unconfirmed redemption).
func tryEvent(ctx context.Context, s runtime.Session, cmd string, args url.Values) (bool, error) {
	data, err := islandCall(ctx, s, cmd, args)
	if err == nil {
		if len(data) == 0 {
			return false, fmt.Errorf("%s 返回空回执，暂不重复请求", cmd)
		}
		return true, nil
	}
	if code, parseErr := exchangeCount(data["error"]); parseErr == nil && code > 0 && code != 10004 {
		return false, nil
	}
	return false, err
}

func eventItem(items map[string]any, id string) (int, error) {
	raw, exists := items[id]
	if !exists {
		return 0, nil
	}
	n, err := exchangeCount(raw)
	if err != nil {
		return 0, fmt.Errorf("活动道具 %s 数量异常", id)
	}
	return n, nil
}

// The original planner compares two greedy strategies, favouring the full
// six-item set on ties. Index 1 consumes ABC, 2 ABCD, 3 ABCE, 4 ABCF, 5 ABCDEF.
var beachEnergy = [6]int{0, 5, 20, 20, 50, 80}
var beachRecipes = [6]string{"", "ABC", "ABCD", "ABCE", "ABCF", "ABCDEF"}
var beachOrder = [5]int{5, 4, 2, 3, 1}

type beachPlan struct {
	stock [6]int
	uses  [6]int
	bonus int
}

func planBeach(stock [6]int, full bool) beachPlan {
	plan := beachPlan{stock: stock}
	for _, tier := range beachOrder {
		if !full && tier == 5 {
			continue
		}
		n := plan.stock[0]
		for _, item := range beachRecipes[tier] {
			n = min(n, plan.stock[item-'A'])
		}
		for _, item := range beachRecipes[tier] {
			plan.stock[item-'A'] -= n
		}
		plan.uses[tier] = n
		plan.bonus += n * beachEnergy[tier]
	}
	return plan
}

func beachStock(ctx context.Context, s runtime.Session) ([6]int, error) {
	var stock [6]int
	state, err := islandState(ctx, s, "beachItems")
	if err != nil {
		return stock, err
	}
	items, ok := state["beachItems"].(map[string]any)
	if !ok {
		return stock, fmt.Errorf("未返回海滩物品库存")
	}
	for i := range stock {
		stock[i], err = eventItem(items, strconv.Itoa(176+i))
		if err != nil {
			return stock, err
		}
	}
	return stock, nil
}

func redeemBeach(ctx context.Context, s runtime.Session, target int) (map[string]any, error) {
	stock, err := beachStock(ctx, s)
	if err != nil {
		return nil, err
	}
	plan := planBeach(stock, true)
	missing := []string{}
	for i, n := range plan.stock {
		if n == 0 {
			missing = append(missing, strconv.Itoa(176+i))
		}
	}
	if alt := planBeach(stock, false); alt.bonus > plan.bonus {
		plan = alt
	}
	total := 0
	redeemed := map[string]int{}
	for _, tier := range beachOrder {
		id := strconv.Itoa(tier)
		for n := 0; n < plan.uses[tier] && total < target; n++ {
			accepted, err := tryEvent(ctx, s, "exchangeBeachReward", url.Values{"index": {id}})
			if err != nil {
				return nil, fmt.Errorf("海滩已兑换约 %d 能量：%w", total, err)
			}
			if !accepted {
				break
			}
			total += beachEnergy[tier]
			redeemed[id]++
		}
	}
	return map[string]any{"target": target, "estimated_energy": total, "redeemed": redeemed, "remaining": max(0, target-total), "needed_items": missing}, nil
}

// ExchangeRiceEnergy follows /exchangeRiceCake2. Targets 800..2000 refer
// to the total energy balance. Other values request incremental energy.
func ExchangeRiceEnergy(target int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) { return redeemRice(ctx, s, target) }
}

func redeemRice(ctx context.Context, s runtime.Session, target int) (map[string]any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	if target <= 0 {
		return nil, fmt.Errorf("汤圆目标能量必须为正整数")
	}
	gap := target
	if target >= 800 && target <= 2000 {
		var err error
		gap, err = energyGap(ctx, s, target)
		if err != nil {
			return nil, err
		}
	}
	value := [6]int{0, 10, 15, 15, 30, 50}
	total := 0
	redeemed := map[string]int{}
	for tier := 5; tier > 0 && total < gap; tier-- {
		id := strconv.Itoa(tier)
		for total < gap {
			ok, err := tryEvent(ctx, s, "exchangeRiceCake", url.Values{"id": {id}})
			if err != nil {
				return nil, fmt.Errorf("汤圆已兑换约 %d 能量：%w", total, err)
			}
			if !ok {
				break
			}
			total += value[tier]
			redeemed[id]++
		}
	}
	return map[string]any{"target": target, "needed": gap, "estimated_energy": total, "redeemed": redeemed, "remaining": max(0, gap-total)}, nil
}

// ExchangeAllEvents is the legacy /exchangeRiceCake operation, which
// actually drains five distinct reward pools in descending tier order.
func ExchangeAllEvents(ctx context.Context, s runtime.Session) (any, error) { return redeemAll(ctx, s) }

func redeemAll(ctx context.Context, s runtime.Session) (map[string]any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	commands := []string{"exchangeRiceCake", "exchangeXmas", "exchangeBeachReward", "goldMineExchange", "candyExchangeAward"}
	redeemed := map[string]int{}
	count := 0
	for tier := 5; tier >= 1; tier-- {
		id := strconv.Itoa(tier)
		for _, cmd := range commands {
			param := "id"
			if cmd == "exchangeBeachReward" {
				param = "index"
			}
			for {
				accepted, err := tryEvent(ctx, s, cmd, url.Values{param: {id}})
				if err != nil {
					return nil, fmt.Errorf("已兑换 %d 次，%s 第 %s 档中断：%w", count, cmd, id, err)
				}
				if !accepted {
					break
				}
				count++
				redeemed[cmd+"-"+id]++
			}
		}
	}
	return map[string]any{"exchanged": count, "redeemed": redeemed}, nil
}

// ProcExchangeLast runs the end-of-event checks at the time the account
// actually starts the job. Invalid timestamps never trigger spending.
func ProcExchangeLast(config map[string]string) runtime.Action {
	cfg := maps.Clone(config)
	return func(ctx context.Context, s runtime.Session) (any, error) {
		now := time.Now()
		var key string
		switch now.Weekday() {
		case time.Saturday:
			key = "active_end_time"
		case time.Monday:
			key = "piece_end_time"
		case time.Sunday:
			return ClaimGuildRewards(ctx, s)
		default:
			return map[string]any{"reason": "今天无需活动收尾"}, nil
		}
		end, err := time.ParseInLocation(time.DateTime, strings.TrimSpace(cfg[key]), time.Local)
		if err != nil {
			return nil, fmt.Errorf("%s 未正确配置，未执行活动收尾", key)
		}
		// A restored backup can be several seasons old. The legacy upper
		// bound alone would redeem inventory every Saturday indefinitely.
		if now.After(end) {
			return nil, fmt.Errorf("%s 已过期（%s），未执行活动收尾", key, end.Format(time.DateOnly))
		}
		if !now.AddDate(0, 0, 1).After(end) {
			return map[string]any{"reason": "尚未到活动收尾时间"}, nil
		}
		if now.Weekday() == time.Monday {
			return SetPiece(10, cfg["setPieceUse10"] == "1")(ctx, s)
		}
		out, err := redeemAll(ctx, s)
		if err != nil {
			return nil, err
		}
		bowl, err := LabaBowl(ctx, s, "3")
		if err != nil {
			return nil, fmt.Errorf("已完成活动兑换，腊八碗操作中断：%w", err)
		}
		out["bowl"] = bowl
		return out, nil
	}
}
