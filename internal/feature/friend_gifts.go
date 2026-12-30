package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

const giftCap = 3

type giftEvent struct {
	name        string
	first, last int
}

var sugarGifts = giftEvent{"sugar", 17, 22}
var diceGifts = giftEvent{"dice", 70, 74}

// Each participant reads only its own inventory inside its own queue.
func (e giftEvent) inventory(ctx context.Context, s runtime.Session) (map[string]int, error) {
	var body map[string]any
	var err error
	key := "xmas"
	if e == sugarGifts {
		key = "sugarItems"
		body, err = call(ctx, s, "getCandyTreeInfo", url.Values{"opUid": {s.Account.ID}})
	} else {
		body, err = reportState(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	data, ok := body[key].(map[string]any)
	if !ok || body["error"] != nil {
		return nil, fmt.Errorf("未获得 %s 活动库存", key)
	}
	stock := make(map[string]int)
	for n := e.first; n <= e.last; n++ {
		id := strconv.Itoa(n)
		if v, exists := data[id]; exists {
			count, err := exchangeCount(v)
			if err != nil {
				return nil, fmt.Errorf("道具 %s 库存无效", id)
			}
			stock[id] = count
		}
	}
	return stock, nil
}

// The old candy rule rotates up to three tied minima. Dice always request
// three copies of the first minimum, even if there are ties.
func (e giftEvent) wanted(stock map[string]int) [giftCap]string {
	var low []string
	for n := e.first; n <= e.last; n++ {
		id := strconv.Itoa(n)
		if len(low) == 0 || stock[id] < stock[low[0]] {
			low = []string{id}
		} else if e == sugarGifts && stock[id] == stock[low[0]] {
			low = append(low, id)
		}
	}
	var order [giftCap]string
	for i := range order {
		order[i] = low[i%len(low)]
	}
	return order
}

type giftRequest struct {
	recipient, family string
	order             [giftCap]string
	limit             int
}
type giftReceipt struct {
	sent int
	full bool
}

func (e giftEvent) donate(req giftRequest) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		var receipt giftReceipt
		if err := requireHelpTarget(s, req.recipient); err != nil {
			return nil, err
		}
		if s.Account.FamilyID == req.family {
			return receipt, nil
		}
		stock, err := e.inventory(ctx, s)
		if err != nil {
			return nil, err
		}
		for _, id := range req.order {
			if receipt.sent >= req.limit {
				break
			}
			if stock[id] == 0 {
				continue
			}
			cmd, params := "sendXmas", url.Values{"fuid": {req.recipient}, "id": {id}}
			if e == sugarGifts {
				cmd, params = "sendSugarItem", url.Values{"opUid": {req.recipient}, "itemId": {id}}
			}
			body, err := call(ctx, s, cmd, params)
			if err != nil {
				return nil, fmt.Errorf("本轮已确认赠送 %d 件，后续结果未确认：%w", receipt.sent, err)
			}
			code := idString(body["error"])
			switch {
			case code == "" || code == "0":
				receipt.sent++
				stock[id]--
			case e == sugarGifts && code == "165" || e == diceGifts && code == "394":
				receipt.full = true
				return receipt, nil
			case e == sugarGifts && code == "156":
				stock[id] = 0
			case e == diceGifts:
				return receipt, nil
			default:
				return nil, fmt.Errorf("已赠送 %d 件，游戏服拒绝后续赠送", receipt.sent)
			}
		}
		return receipt, nil
	}
}

type giftTarget struct {
	family  string
	friends []string
}

func MakeFriendGift(ctx context.Context, queue QueueAction, recipient string, accountIDs []string, sugar, dice bool) (any, error) {
	if !sugar && !dice {
		return nil, fmt.Errorf("糖果和骰子活动均未启用")
	}
	donors, err := coopIDs(accountIDs)
	if err != nil {
		return nil, err
	}
	value, err := queue(ctx, recipient, "gift-friends", func(ctx context.Context, s runtime.Session) (any, error) {
		ids, err := rankedPlayers(ctx, s, "friendsRank", "friends")
		return giftTarget{s.Account.FamilyID, ids}, err
	})
	if err != nil {
		return nil, err
	}
	target, ok := value.(giftTarget)
	if !ok {
		return nil, fmt.Errorf("未取得收件账号的好友名单")
	}
	result := map[string]any{"id": recipient}
	completed := 0
	for _, event := range []giftEvent{sugarGifts, diceGifts} {
		if event == sugarGifts && !sugar || event == diceGifts && !dice {
			continue
		}
		value, err := queue(ctx, recipient, "gift-inventory", func(ctx context.Context, s runtime.Session) (any, error) {
			stock, err := event.inventory(ctx, s)
			if err != nil {
				return nil, err
			}
			return event.wanted(stock), nil
		})
		if err != nil {
			return nil, fmt.Errorf("已赠送 %d 件：%w", completed, err)
		}
		order, ok := value.([giftCap]string)
		if !ok {
			return nil, fmt.Errorf("未取得有效的赠送需求")
		}
		count := 0
		for _, friend := range target.friends {
			if !slices.Contains(donors, friend) {
				continue
			}
			req := giftRequest{recipient: recipient, family: target.family, order: order, limit: giftCap - count}
			value, err := queue(ctx, friend, "gift-"+event.name, event.donate(req))
			if err != nil {
				return nil, fmt.Errorf("此前已赠送 %d 件：%w", completed, err)
			}
			receipt, ok := value.(giftReceipt)
			if !ok {
				return nil, fmt.Errorf("未取得有效赠送回执")
			}
			count += receipt.sent
			completed += receipt.sent
			if receipt.full || count >= giftCap {
				break
			}
		}
		result[event.name] = count
	}
	result["completed"] = completed
	return result, nil
}

// ProcMakeFriendGift takes an explicit recipient set instead of embedding a
// fixed guild ID. A failed recipient does not cancel unrelated recipients.
func ProcMakeFriendGift(ctx context.Context, queue QueueAction, recipients, accountIDs []string, sugar, dice bool) (any, error) {
	ids, err := coopIDs(recipients)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("没有符合条件的收件账号")
	}
	if !sugar && !dice {
		return nil, fmt.Errorf("糖果和骰子活动均未启用")
	}
	results := make([]any, 0, len(ids))
	failures := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := MakeFriendGift(ctx, queue, id, accountIDs, sugar, dice)
		if err != nil {
			failures++
			results = append(results, map[string]any{"id": id, "error": err.Error()})
			continue
		}
		results = append(results, result)
	}
	return map[string]any{"results": results, "completed": len(ids) - failures, "failed": failures}, ctx.Err()
}
