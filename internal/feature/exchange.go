package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// DoneUserPiece inventories the current account against the daily ten-set
// limit. The legacy cross-account donation phase is intentionally separate.
func DoneUserPiece(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	state, err := islandState(ctx, session, "getPiecePrizeTimes")
	if err != nil {
		return nil, err
	}
	claimed, err := exchangeCount(state["getPiecePrizeTimes"])
	if err != nil {
		return nil, fmt.Errorf("alive 未返回有效的今日拼图领奖次数")
	}
	remaining := max(0, 10-claimed)
	data, err := islandCall(ctx, session, "getPieceList", nil)
	if err != nil {
		return nil, err
	}
	list, ok := data["pieceList"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回拼图列表")
	}
	available := remaining
	stock := make(map[string]int)
	short := make(map[string]int)
	for i := 1; i <= 9; i++ {
		id := strconv.Itoa(i)
		piece, _ := list[id].(map[string]any)
		total := 0
		// The game may omit an empty slot. Include pieces already on the board.
		for _, key := range []string{"count", "set"} {
			if raw, exists := piece[key]; exists {
				n, err := exchangeCount(raw)
				if err != nil {
					return nil, fmt.Errorf("拼图 %s 的 %s 数量异常", id, key)
				}
				total += n
			}
		}
		stock[id] = total
		short[id] = max(0, remaining-total)
		available = min(available, total)
	}
	return map[string]any{"claimed_today": claimed, "remaining": remaining, "available_sets": available, "stock": stock, "missing": short}, nil
}

func exchangeCount(raw any) (int, error) {
	n, err := strconv.ParseUint(idString(raw), 10, 31)
	return int(n), err
}

// energyGap follows the old accounting rule for the event and ordinary energy.
func energyGap(ctx context.Context, session runtime.Session, target int) (int, error) {
	state, err := islandState(ctx, session)
	if err != nil {
		return 0, err
	}
	energy, err := exchangeCount(state["energy"])
	if err != nil {
		return 0, fmt.Errorf("未返回有效能量")
	}
	event := 0
	if raw, exists := state["elevenEnergy"]; exists {
		event, err = exchangeCount(raw)
		if err != nil {
			return 0, fmt.Errorf("活动能量数量异常")
		}
	}
	return max(0, target-energy-event), nil
}

// ExchangeXmas treats 800 through 2000 as a total balance, as in the old
// console. Other positive targets specify additional energy.
func ExchangeXmas(target int) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		if target <= 0 {
			return nil, fmt.Errorf("兑换目标必须为正数")
		}
		gap := target
		if target >= 800 && target <= 2000 {
			var err error
			gap, err = energyGap(ctx, session, target)
			if err != nil {
				return nil, err
			}
		}
		// Only credit tiers accepted by the server. The old loop also
		// counted the next tier on a failed exchange.
		value := [...]int{0, 10, 15, 15, 30, 50}
		redeemed := map[string]int{}
		rejected := map[string]int{}
		total := 0
		for tier := 5; tier > 0 && total < gap; {
			id := strconv.Itoa(tier)
			data, err := islandCall(ctx, session, "exchangeXmas", url.Values{"id": {id}})
			if err != nil {
				code, parseErr := exchangeCount(data["error"])
				if parseErr != nil || code == 10004 || code == 0 {
					return nil, fmt.Errorf("已兑换约 %d 能量：%w", total, err)
				}
				rejected[id] = code
				tier--
				continue
			}
			redeemed[id]++
			total += value[tier]
		}
		return map[string]any{"target": target, "needed": gap, "estimated_energy": total, "redeemed": redeemed, "rejected": rejected, "remaining": max(0, gap-total)}, nil
	}
}

// GetMailPrizeWithEnergy stops once the target balance is reached. Each
// matching mail is indivisible, so the last claim may exceed the target.
func GetMailPrizeWithEnergy(title string, amount int, maxMails ...int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		p, err := planMail(ctx, s, "claim-energy-mail", title, "", amount, maxMails)
		if err != nil {
			return nil, err
		}
		if err = p.claim(ctx, s); err != nil {
			return nil, err
		}
		result := p.summary()
		result["claimed"] = len(p.selected)
		result["target"] = amount
		result["claimed_energy"] = p.estimated
		return result, nil
	}
}
