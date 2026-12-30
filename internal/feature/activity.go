package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// UseShovels uses shovels for this account. An empty target uses 20 on itself, otherwise 5 on that uid.
func UseShovels(ctx context.Context, session runtime.Session, target string, limit ...int) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	times := 20
	extra := url.Values{}
	if target != "" && target != session.Account.ID {
		times = 5
		extra.Set("targetUid", target)
	}
	if len(limit) > 0 && limit[0] != 0 {
		if limit[0] < 1 || limit[0] > times {
			return nil, fmt.Errorf("铲子次数须在 1 至 %d 之间", times)
		}
		times = limit[0]
	}
	for i := 0; i < times; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := accepted(ctx, session, "useShovel", extra); err != nil {
			return nil, fmt.Errorf("已用 %d 铲，停止：%w", i, err)
		}
	}
	return map[string]any{"used": times, "target": target}, nil
}

// ClaimBeachLines claims both beach reward directions for rows 0 through 4.
func ClaimBeachLines(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	claimed := 0
	for direction := 0; direction <= 1; direction++ {
		for index := 0; index <= 4; index++ {
			body, err := call(ctx, session, "getBeachLineRewards", url.Values{
				"index":     {strconv.Itoa(index)},
				"direction": {strconv.Itoa(direction)},
			})
			if err != nil {
				return nil, err
			}
			if body["error"] == nil && len(body) > 0 {
				claimed++
			}
		}
	}
	return map[string]any{"claimed": claimed, "attempts": 10}, nil
}

// ExchangeBeach retains the console's one-set option.
func ExchangeBeach(ctx context.Context, session runtime.Session, index int) (any, error) {
	return redeemBeachTier(ctx, session, index, false)
}

// ExchangeBeachAll implements the legacy ExchangeBeachRewardH action.
// Use the current inventory as an upper bound even when the server keeps
// reporting successful submissions.
func ExchangeBeachAll(ctx context.Context, session runtime.Session, index int) (any, error) {
	return redeemBeachTier(ctx, session, index, true)
}

func redeemBeachTier(ctx context.Context, s runtime.Session, index int, all bool) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	if index < 1 || index > 5 {
		return nil, fmt.Errorf("海滩套装须为 1 至 5")
	}
	stock, err := beachStock(ctx, s)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"index": index, "exchanged": 0}
	base := min(stock[0], stock[1], stock[2])
	if index >= 2 && index <= 4 && stock[3]+stock[4]+stock[5] >= base {
		result["reason"] = fmt.Sprintf("按旧版保留材料，179 至 181 合计 %d，176 至 178 最少 %d", stock[3]+stock[4]+stock[5], base)
		return result, nil
	}
	limit := base
	for _, item := range beachRecipes[index] {
		limit = min(limit, stock[item-'A'])
	}
	if limit == 0 {
		result["reason"] = "所选海滩套装材料不足"
		return result, nil
	}
	if !all {
		limit = 1
	}
	for done := 0; done < limit; done++ {
		data, err := islandCall(ctx, s, "exchangeBeachReward", url.Values{"index": {strconv.Itoa(index)}})
		if err != nil {
			return nil, fmt.Errorf("已兑换 %d 套：%w", done, err)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("已兑换 %d 套，本次回执为空，已停止", done)
		}
		result["exchanged"] = done + 1
	}
	return result, nil
}

// OpenSteamBox opens this account's rice-cake box.
func OpenSteamBox(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	body, err := islandCall(ctx, session, "openSteamBox", url.Values{"fuid": {session.Account.ID}})
	if err != nil {
		return nil, err
	}
	box, _ := body["steamBox"].(map[string]any)
	start := reportNumber(box["startTime"])
	if start == nil || *start < 0 {
		return nil, fmt.Errorf("未收到汤圆蒸箱的开始时间，无法确认开启结果")
	}
	return map[string]any{"opened": true, "start_time": *start}, nil
}

// ExchangeRiceCake exchanges rice cakes down from the target id until the server rejects it.
func ExchangeRiceCake(ctx context.Context, session runtime.Session, target int) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	if target <= 0 {
		target = 1
	}
	exchanged := 0
	for id := target; id >= 1; id-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := call(ctx, session, "exchangeRiceCake", url.Values{"id": {strconv.Itoa(id)}})
		if err != nil {
			return nil, err
		}
		if _, failed := body["error"]; failed {
			if id == target {
				continue
			}
			break
		}
		exchanged++
	}
	return map[string]any{"exchanged": exchanged}, nil
}

// DiceResult retains the confirmed roll count even on a rejected command.
// The runtime can log the rejection without dropping that partial result.
type DiceResult map[string]any

func (r DiceResult) OutcomeError() error {
	if code, ok := r["error_code"].(int64); ok {
		return fmt.Errorf("游戏服拒绝投骰，错误码 %d", code)
	}
	return nil
}

// ThrowDice and its scheduled equivalent use the same legacy one-second
// cadence. An unconfirmed roll must never be repeated automatically.
func ThrowDice(ctx context.Context, s runtime.Session, amount int) (any, error) {
	return rollDice(ctx, s, amount)
}

func rollDice(ctx context.Context, s runtime.Session, amount int) (DiceResult, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	if amount <= 0 {
		return nil, fmt.Errorf("投骰次数必须为正整数")
	}
	result := DiceResult{"requested": amount, "rolled": 0, "attempts": 0, "remaining": amount}
	for i := 0; i < amount; i++ {
		if i > 0 {
			if err := pauseAction(ctx, time.Second); err != nil {
				return nil, fmt.Errorf("已经投骰 %d 次，中断：%w", i, err)
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("已经投骰 %d 次，中断：%w", i, err)
		}
		body, err := call(ctx, s, "throwDice", nil)
		if err != nil {
			return nil, fmt.Errorf("已确认投骰 %d 次，第 %d 次请求失败，未重试：%w", i, i+1, err)
		}
		result["attempts"] = i + 1
		if n := eventCounter(body["richmanDice"]); n != nil {
			result["richman_dice"] = *n
			result["can_throw_dice"] = *n > 0
		}
		if raw, present := body["error"]; present {
			code := reportNumber(raw)
			if code == nil {
				return nil, fmt.Errorf("已确认投骰 %d 次，第 %d 次错误码异常，已停止", i, i+1)
			}
			if *code != 0 {
				result["error_code"] = *code
				result["reason"] = fmt.Sprintf("游戏服拒绝第 %d 次投骰，错误码 %d，已停止", i+1, *code)
				return result, nil
			}
		}
		if len(body) == 0 {
			return nil, fmt.Errorf("已确认投骰 %d 次，第 %d 次返回空回执，未重试", i, i+1)
		}
		result["rolled"] = i + 1
		result["remaining"] = amount - i - 1
	}
	return result, nil
}

// LabaBowl fills, claims, helps, or refreshes this account's laba bowl.
// flag 0 fills and claims once, 1 requests help, 2 refreshes, 3 repeats fill and claim.
func LabaBowl(ctx context.Context, session runtime.Session, flag string) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	switch flag {
	case "1":
		body, err := islandCall(ctx, session, "enterLabaBowl", url.Values{"fuid": {session.Account.ID}})
		if err != nil {
			return nil, err
		}
		helped := 0
		bowl, _ := body["labaBowl"].(map[string]any)
		for _, item := range asList(bowl["slotList"]) {
			slot, _ := item.(map[string]any)
			_, occupied := slot["fuid"]
			if slot == nil || occupied || int(numberOf(slot["rewardItemId"])) != 2 {
				continue
			}
			no := reportNumber(slot["no"])
			if no == nil || *no < 0 {
				return nil, fmt.Errorf("腊八碗能量槽编号无效")
			}
			accepted, err := tryEvent(ctx, session, "labaRequestHelp", url.Values{"id": {strconv.FormatInt(*no, 10)}})
			if err != nil {
				return nil, err
			}
			if accepted {
				helped++
			}
		}
		return map[string]any{"helped": helped}, nil
	case "2":
		if _, err := islandCall(ctx, session, "refreshLabaCd", nil); err != nil {
			return nil, err
		}
		return map[string]any{"refreshed": true}, nil
	case "3":
		rounds := 0
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			claimed, err := fillAndClaimLaba(ctx, session)
			if err != nil {
				return nil, err
			}
			if !claimed {
				return map[string]any{"rounds": rounds, "attempts": rounds + 1}, nil
			}
			rounds++
			if _, err := islandCall(ctx, session, "refreshLabaCd", nil); err != nil {
				return nil, err
			}
		}
	case "0":
		claimed, err := fillAndClaimLaba(ctx, session)
		if err != nil {
			return nil, err
		}
		return map[string]any{"claimed": claimed}, nil
	default:
		return nil, fmt.Errorf("腊八碗操作须指定 0 至 3")
	}
}

func fillAndClaimLaba(ctx context.Context, session runtime.Session) (bool, error) {
	for slot := 1; slot <= 8; slot++ {
		if _, err := call(ctx, session, "fillLabaBowl", url.Values{
			"fuid": {session.Account.ID},
			"idx":  {strconv.Itoa(slot)},
		}); err != nil {
			return false, err
		}
	}
	return tryEvent(ctx, session, "getLabaBowlPrize", nil)
}

// The legacy self-tree operation ends at the first candy. Keep the
// selected attempt budget even if an open position gives a non-candy item.
func HitOwnCandy(ctx context.Context, session runtime.Session, amount int) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	if amount <= 0 {
		amount = 1
	}
	return hitCandyPositions(ctx, session, session.Account.ID, 1, amount)
}

// RefreshCandy refreshes this account's candy tree.
func RefreshCandy(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	if _, err := islandCall(ctx, session, "refreshCandyTree", nil); err != nil {
		return nil, err
	}
	return map[string]any{"refreshed": true}, nil
}

func call(ctx context.Context, session runtime.Session, cmd string, extra url.Values) (map[string]any, error) {
	return session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, cmd, extra)
}
