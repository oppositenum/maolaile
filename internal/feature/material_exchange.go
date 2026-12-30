package feature

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// A material request crosses queues sequentially. Keep its snapshots local to the
// coordinator; a cancelled caller must never race a still-running worker.
type materialRequest struct {
	before  map[string]int
	want    []string
	friends []string
}
type materialReceipt struct {
	accepted []string
	notes    []string
}

func riceInventory(ctx context.Context, s runtime.Session) (map[string]int, error) {
	state, e := reportState(ctx, s, "riceCake")
	if e != nil {
		return nil, e
	}
	raw, ok := state["riceCake"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回汤圆库存")
	}
	items := make(map[string]int, 5)
	for i := 98; i <= 102; i++ {
		id := strconv.Itoa(i)
		n, e := eventItem(raw, id)
		if e != nil {
			return nil, e
		}
		items[id] = n
	}
	return items, nil
}

func beachItemsByID(stock [6]int) map[string]int {
	out := make(map[string]int, 6)
	for i, n := range stock {
		out[strconv.Itoa(176+i)] = n
	}
	return out
}

// Legacy getRiceNums chooses the limiting ingredient before rounding the
// number of sets. Work in half-sets so a spare sesame or peanut breaks a tie.
// This is separate from planRice's count of complete recipes for mail claims.
func riceGiftID(p *ricePlan) string {
	strawberry := 0
	for _, x := range p.Ingredients {
		if x.ID == "102" {
			strawberry = x.Owned + x.InMail
		}
	}
	lowest, id := 0, ""
	for _, x := range p.Ingredients {
		eligible := min(x.InMail, max(0, strawberry*x.PerSet-x.Owned))
		units := (x.Owned + eligible) * 2 / x.PerSet
		if id == "" || (units > 0 && units < lowest) {
			lowest, id = units, x.ID
		}
	}
	return id
}

func requestMaterials(beach bool, target int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		req := materialRequest{}
		if beach {
			stock, e := beachStock(ctx, s)
			if e != nil {
				return nil, e
			}
			req.before = beachItemsByID(stock)
			// Reserve the complete six-item recipes before computing missing pieces.
			for i, n := range planBeach(stock, true).stock {
				if n == 0 {
					req.want = append(req.want, strconv.Itoa(176+i))
				}
			}
		} else {
			if target >= 800 && target <= 2000 {
				gap, e := energyGap(ctx, s, target)
				if e != nil {
					return nil, e
				}
				if gap == 0 {
					return req, nil
				}
			}
			// Include unopened ingredient mail in the recipe estimate. Never open it.
			p, e := planRice(ctx, s, 0)
			if e != nil {
				return nil, e
			}
			req.before = make(map[string]int)
			for _, i := range p.Ingredients {
				req.before[i.ID] = i.Owned
			}
			req.want = []string{riceGiftID(p)}
		}
		if len(req.want) == 0 {
			return req, nil
		}
		base := slices.Clone(req.want)
		for len(req.want) < giftCap {
			req.want = append(req.want, base[len(req.want)%len(base)])
		}
		ids, e := rankedPlayers(ctx, s, "friendsRank", "friends")
		req.friends = ids
		return req, e
	}
}

func sendMaterials(day, recipient string, beach bool, wanted []string, limit int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		var r materialReceipt
		if e := requireHelpTarget(s, recipient); e != nil {
			return nil, e
		}
		var spare, actual map[string]int
		if beach {
			stock, e := beachStock(ctx, s)
			if e != nil {
				return nil, e
			}
			spare = beachItemsByID(planBeach(stock, true).stock)
			actual = beachItemsByID(stock)
		} else {
			stock, e := riceInventory(ctx, s)
			if e != nil {
				return nil, e
			}
			// Legacy rice transfers are one item per matching friend.
			largest := 0
			for _, n := range stock {
				largest = max(largest, n)
			}
			if largest == 0 || stock[wanted[0]] != largest {
				return r, nil
			}
			actual = stock
			spare = maps.Clone(stock)
			limit = 1
		}
		for _, id := range wanted {
			if len(r.accepted) >= limit {
				break
			}
			if spare[id] <= 0 {
				continue
			}
			cmd, args := "sendRiceCake", url.Values{"id": {id}, "fuid": {recipient}}
			if beach {
				cmd, args = "sendBeachItem", url.Values{"itemId": {id}, "fuid": {recipient}}
			}
			if day != time.Now().Format(time.DateOnly) {
				return nil, fmt.Errorf("日期已变化，停止供料")
			}
			reply, e := islandCall(ctx, s, cmd, args)
			// The game adapter removes error:0, sometimes leaving an empty
			// object. Require a fresh donor debit before continuing in that case.
			confirmed := len(reply) > 0
			if e == nil && reply != nil && !confirmed {
				if beach {
					after, err := beachStock(ctx, s)
					confirmed = err == nil && beachItemsByID(after)[id] == actual[id]-1
				} else {
					after, err := riceInventory(ctx, s)
					confirmed = err == nil && after[id] == actual[id]-1
				}
			}
			if e != nil || !confirmed {
				if code := reportNumber(reply["error"]); code != nil && *code > 0 && *code < 10000 {
					r.notes = append(r.notes, fmt.Sprintf("%s 供料 %s 未受理（%d）", s.Account.ID, id, *code))
					spare[id] = 0
					continue
				}
				return nil, fmt.Errorf("供料账号 %s 本轮已受理 %d 件，材料 %s 回执未确认，停止后续赠送和兑换", s.Account.ID, len(r.accepted), id)
			}
			r.accepted = append(r.accepted, id)
			spare[id]--
			actual[id]--
		}
		return r, nil
	}
}

// ExchangeWithMaterials runs outside all account workers. Only the recipient
// decides the deficit; each actual donor reads and spends its own stock.
func ExchangeWithMaterials(ctx context.Context, q QueueAction, recipient string, donors []string, cfg map[string]string) (any, error) {
	cfg = maps.Clone(cfg)
	activity := cfg["active_name"]
	beach := activity == "海滩活动"
	if !beach && activity != "汤圆活动" {
		return nil, fmt.Errorf("补料兑换仅适用于海滩或汤圆活动")
	}
	ids, e := coopIDs(donors)
	if e != nil || len(ids) == 0 {
		return nil, fmt.Errorf("请设置有效的供料账号名单")
	}
	key := "daily_steam_energy"
	if beach {
		key = "daily_beach_energy"
	}
	target, e := strconv.Atoi(strings.TrimSpace(cfg[key]))
	if e != nil || target <= 0 {
		return nil, fmt.Errorf("请先设置正数兑换目标 %s", key)
	}
	day := time.Now().Format(time.DateOnly)
	if time.Now().Weekday() == time.Sunday && !beach {
		return map[string]any{"activity": activity, "reason": "星期日暂停汤圆赠送和兑换"}, nil
	}
	v, e := q(ctx, recipient, "material-plan", requestMaterials(beach, target))
	if e != nil {
		return nil, e
	}
	req, ok := v.(materialRequest)
	if !ok {
		return nil, fmt.Errorf("未取得有效补料计划")
	}
	notes := []string{}
	sent := map[string]int{}
	total := 0
	for _, id := range req.friends {
		if total >= giftCap || len(req.want) == 0 {
			break
		}
		if !slices.Contains(ids, id) || id == recipient {
			continue
		}
		if day != time.Now().Format(time.DateOnly) {
			return nil, fmt.Errorf("日期已变化，此前已受理 %d 件", total)
		}
		value, err := q(ctx, id, "material-send", sendMaterials(day, recipient, beach, slices.Clone(req.want), giftCap-total))
		if err != nil {
			return nil, fmt.Errorf("前序共受理 %d 件：%w", total, err)
		}
		r, ok := value.(materialReceipt)
		if !ok {
			return nil, fmt.Errorf("赠送结果未知，前序已受理 %d 件", total)
		}
		notes = append(notes, r.notes...)
		for _, item := range r.accepted {
			total++
			sent[item]++
			n := slices.Index(req.want, item)
			if n < 0 {
				return nil, fmt.Errorf("赠送明细与计划不符，已受理 %d 件", total)
			}
			req.want = slices.Delete(req.want, n, n+1)
		}
		if len(r.accepted) > 0 {
			notes = append(notes, id+" 已受理 "+strings.Join(r.accepted, "、"))
		}
	}
	if total == 0 {
		notes = append(notes, "本次未补料，按实际库存检查兑换")
	}
	result, e := q(ctx, recipient, "material-exchange", func(ctx context.Context, s runtime.Session) (any, error) {
		if day != time.Now().Format(time.DateOnly) {
			return nil, fmt.Errorf("日期已变化，未兑换")
		}
		received := 0
		if total > 0 {
			var stock map[string]int
			if beach {
				after, err := beachStock(ctx, s)
				if err != nil {
					return nil, err
				}
				stock = beachItemsByID(after)
			} else {
				after, err := riceInventory(ctx, s)
				if err != nil {
					return nil, err
				}
				stock = after
			}
			for id, n := range sent {
				received += min(n, max(0, stock[id]-req.before[id]))
			}
			if received < total {
				notes = append(notes, fmt.Sprintf("有 %d 件未在库存中确认，不重复赠送，不领取邮件", total-received))
			}
		}
		value, err := ProcExchangeDaily(cfg)(ctx, s)
		if err != nil {
			return nil, err
		}
		out, ok := value.(map[string]any)
		if !ok || out == nil {
			return nil, fmt.Errorf("兑换结果未确认")
		}
		out["material_sent"], out["material_received"], out["material_notes"] = total, received, notes
		return out, nil
	})
	if e != nil {
		return nil, fmt.Errorf("补料已受理 %d 件：%w", total, e)
	}
	return result, nil
}
