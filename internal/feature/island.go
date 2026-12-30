package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func islandPause(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func islandError(cmd string, data map[string]any) error {
	if data == nil {
		return fmt.Errorf("%s 缺少响应", cmd)
	}
	if raw := data["error"]; raw != nil {
		code, err := strconv.Atoi(idString(raw))
		if err != nil {
			return fmt.Errorf("%s 返回异常错误码", cmd)
		}
		if code != 0 {
			return fmt.Errorf("%s 返回错误码 %d", cmd, code)
		}
	}
	return nil
}

func islandCall(ctx context.Context, session runtime.Session, cmd string, params url.Values) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := call(ctx, session, cmd, params)
	if err != nil {
		return nil, err
	}
	return body, islandError(cmd, body)
}

func islandState(ctx context.Context, session runtime.Session, fields ...string) (map[string]any, error) {
	data, err := session.Game.State(ctx, fields...)
	if err != nil {
		return nil, err
	}
	return data, islandError("alive", data)
}

// BuildUp checks the full island cost before each pass, then repairs damage
// and buys only the missing levels. No external share is performed.
func BuildUp(amount, star int) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		if amount <= 0 || star < 0 {
			return nil, fmt.Errorf("过岛次数必须为正数，星星上限不能为负数")
		}
		completed, fixed, upgraded := 0, 0, 0
		reason := ""
		for completed < amount {
			if completed > 0 {
				if err := islandPause(ctx, time.Second); err != nil {
					return nil, err
				}
			}
			state, err := islandState(ctx, session, "buildPrice")
			if err != nil {
				return nil, err
			}
			stars, ok := state["star"].(float64)
			if !ok {
				return nil, fmt.Errorf("未返回星星数量")
			}
			if stars > float64(star) {
				reason = "已超过星星上限"
				break
			}
			gold, ok := state["gold"].(float64)
			if !ok {
				return nil, fmt.Errorf("未返回金币余额")
			}
			cost, err := islandPrice(state)
			if err != nil {
				return nil, err
			}
			if gold < cost {
				reason = "金币不足"
				break
			}

			visit, err := islandCall(ctx, session, "visitIsland", url.Values{"targetUid": {session.Account.ID}})
			if err != nil {
				return nil, err
			}
			island, _ := visit["island"].(map[string]any)
			var repairs, levels []string
			for i := 1; i <= 5; i++ {
				id := strconv.Itoa(i)
				b, _ := island[id].(map[string]any)
				lv, ok := b["lv"].(float64)
				if !ok || lv < 0 || lv > 5 || float64(int(lv)) != lv {
					return nil, fmt.Errorf("建筑 %s 等级缺失或异常", id)
				}
				if numberOf(b["isBroken"]) == 1 {
					repairs = append(repairs, id)
				}
				for n := int(lv); n < 5; n++ {
					levels = append(levels, id)
				}
			}
			for _, id := range repairs {
				data, err := islandCall(ctx, session, "buildFix", url.Values{"id": {id}})
				if err != nil {
					return nil, err
				}
				b, _ := data["building"].(map[string]any)
				if numberOf(b["lv"]) <= 0 {
					return nil, fmt.Errorf("建筑 %s 修复结果无法确认", id)
				}
				fixed++
			}
			if len(levels) == 0 {
				reason = "当前建筑均已满级"
				break
			}
			var last map[string]any
			for _, id := range levels {
				last, err = islandCall(ctx, session, "buildUp", url.Values{"id": {id}})
				if err != nil {
					return nil, fmt.Errorf("已过 %d 岛，已升级 %d 次：%w", completed, upgraded, err)
				}
				upgraded++
			}
			current, _ := last["island"].(map[string]any)
			id, err := strconv.Atoi(idString(current["id"]))
			if err != nil || id < 1 {
				return nil, fmt.Errorf("末次升级未返回有效岛屿编号，已停止领奖和后续升级")
			}
			if _, err := islandCall(ctx, session, "getIslandPrize", url.Values{"id": {strconv.Itoa(id)}}); err != nil {
				return nil, err
			}
			if _, err := islandCall(ctx, session, "getIslandEnergy", nil); err != nil {
				return nil, err
			}
			completed++
		}
		return map[string]any{"completed": completed, "repaired": fixed, "upgraded": upgraded, "reason": reason}, nil
	}
}

func islandPrice(state map[string]any) (float64, error) {
	prices, _ := state["buildPrice"].(map[string]any)
	total := 0.0
	for i := 1; i <= 5; i++ {
		building, _ := prices[strconv.Itoa(i)].(map[string]any)
		for level := 1; level <= 5; level++ {
			price, ok := building[strconv.Itoa(level)].(float64)
			if !ok || price < 0 {
				return 0, fmt.Errorf("alive 未返回完整建筑价格 buildPrice，停止升级")
			}
			total += price
		}
	}
	return total, nil
}

// SetPiece fills the nine cells and can use wildcards for up to three gaps.
// Only cells newly placed by the current round can be rolled back.
func SetPiece(amount int, useCommon bool) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		if amount <= 0 {
			return nil, fmt.Errorf("拼图次数必须为正数")
		}
		completed, common := 0, 0
		reason := ""
		for completed < amount {
			missing, err := missingPieces(ctx, session)
			if err != nil {
				return nil, err
			}
			placed := make(map[string]string)
			place := func(id, kind, common string) error {
				body, err := islandCall(ctx, session, "setPiece", url.Values{"id": {id}, "type": {kind}, "common": {common}})
				// An unavailable piece can be replaced with a wildcard. A
				// fresh board is authoritative before claiming anything.
				if err != nil && kind == "0" && body != nil && body["error"] != nil && idString(body["error"]) != "10004" {
					return nil
				}
				if err == nil && kind == "0" {
					placed[id] = common
				}
				return err
			}
			for _, id := range missing {
				if err := place(id, "0", "0"); err != nil {
					return nil, err
				}
			}
			missing, err = missingPieces(ctx, session)
			if err != nil {
				return nil, err
			}
			if useCommon && len(missing) > 0 && len(missing) <= 3 {
				for _, id := range missing {
					if err := place(id, "0", "1"); err != nil {
						return nil, err
					}
				}
				missing, err = missingPieces(ctx, session)
				if err != nil {
					return nil, err
				}
			}
			for _, id := range missing {
				delete(placed, id)
			}
			if len(missing) == 0 {
				prize, err := islandCall(ctx, session, "getPiecePrize", nil)
				if err != nil && prize == nil {
					return nil, err
				}
				if err == nil && prize["getItem"] != nil {
					completed++
					for _, kind := range placed {
						if kind == "1" {
							common++
						}
					}
					continue
				}
				reason = "拼图未返回奖励"
				if err != nil {
					reason = err.Error()
				}
			} else {
				reason = "拼图材料不足"
			}
			for i := 1; i <= 9; i++ {
				id := strconv.Itoa(i)
				if kind, ok := placed[id]; ok {
					if err := place(id, "1", kind); err != nil {
						return nil, fmt.Errorf("撤回拼图 %s 失败：%w", id, err)
					}
				}
			}
			break
		}
		return map[string]any{"completed": completed, "common_used": common, "reason": reason}, nil
	}
}

func missingPieces(ctx context.Context, session runtime.Session) ([]string, error) {
	data, err := islandCall(ctx, session, "getPieceList", nil)
	if err != nil {
		return nil, err
	}
	list, _ := data["pieceList"].(map[string]any)
	var missing []string
	for i := 1; i <= 9; i++ {
		id := strconv.Itoa(i)
		piece, _ := list[id].(map[string]any)
		set, ok := piece["set"].(float64)
		if !ok {
			return nil, fmt.Errorf("拼图 %s 缺少放置状态", id)
		}
		if set == 0 {
			missing = append(missing, id)
		}
	}
	return missing, nil
}

func DayDraw(ctx context.Context, s runtime.Session) (int, error) {
	d, e := reportState(ctx, s, "dayDraw")
	if e != nil {
		return 0, e
	}
	spent := reportNumber(d["dayDraw"])
	if spent == nil || *spent < 0 {
		return 0, fmt.Errorf("未确认今日转盘进度")
	}
	return int(*spent), nil
}

// Draw applies the legacy starting energy threshold and star tiers. A draw
// requiring player interaction is reported instead of choosing a target.
func Draw(amount, drawMulti, stock int, mode string, autoEvents bool) runtime.Action {
	return DrawOptions{}.Draw(amount, drawMulti, stock, mode, autoEvents)
}

func (opts DrawOptions) Draw(amount, drawMulti, stock int, mode string, autoEvents bool) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		if amount <= 0 || drawMulti < 1 || drawMulti > 5 || stock < 0 || (mode != "" && mode != "0" && mode != "1") {
			return nil, fmt.Errorf("转盘次数须为正整数，倍率 1 至 5，能量阈值非负，模式 0 或 1")
		}
		budget := opts.EnergyTarget
		if budget > 0 {
			spent, e := DayDraw(ctx, session)
			if e != nil {
				return nil, e
			}
			if spent >= budget {
				return map[string]any{"drawn": 0, "day_draw": spent, "reason": "今日已达转盘目标"}, nil
			}
			budget -= spent
		}
		warnings := []string{}
		optional := optionalGameCall(ctx, session, &warnings)
		for _, cmd := range []string{"getFreeEnergy", "autoFriendEnergy"} {
			if err := optional(cmd, nil); err != nil {
				return nil, err
			}
		}
		state, err := islandState(ctx, session, "energy", "star")
		if err != nil {
			return nil, err
		}
		energy, ok := state["energy"].(float64)
		if !ok || energy < 0 {
			return nil, fmt.Errorf("未返回有效能量")
		}
		stars, ok := state["star"].(float64)
		if !ok || stars < 0 {
			return nil, fmt.Errorf("未返回有效星星数量")
		}
		multi := drawMulti
		switch {
		case stars < 100:
			multi = 1
		case stars < 200:
			multi = 2
		case stars < 450:
			multi = 3
		}
		if opts.EnergyTarget > 0 {
			multi = min(multi, drawMulti, budget)
		}
		draws := min(amount, int(energy)/multi)
		if opts.EnergyTarget > 0 {
			draws = min(draws, budget/multi)
		}
		if energy < float64(stock) || draws == 0 {
			return map[string]any{"drawn": 0, "energy": energy, "reason": "未满足起始能量或倍率要求", "warnings": warnings}, nil
		}
		if opts.DrawPet {
			if _, e := DrawCompanion(ctx, session); e != nil {
				return nil, e
			}
		}
		var petUpgrades *int
		var boxHelp string
		if opts.UpgradePets {
			count, e := upgradePets(ctx, session)
			petUpgrades = &count
			if e != nil {
				warnings = append(warnings, "宠物升级："+e.Error())
			}
		}
		if opts.ActivatePets {
			if e := activateDrawPets(ctx, session); e != nil {
				return nil, e
			}
		}
		if err := optional("followCompanion", url.Values{"id": {"2"}}); err != nil {
			return nil, err
		}
		results := map[string]int{}
		drawn, events := 0, 0
		reason := ""
		for drawn < draws && energy >= float64(multi) {
			if err := islandPause(ctx, 2100*time.Millisecond); err != nil {
				return nil, err
			}
			if opts.EnergyTarget > 0 {
				// A manual client can advance the same account while this batch runs.
				spent, e := DayDraw(ctx, session)
				if e != nil {
					return nil, e
				}
				if spent >= opts.EnergyTarget {
					reason = "今日已达转盘目标"
					break
				}
				multi = min(multi, opts.EnergyTarget-spent)
			}
			body, err := islandCall(ctx, session, "draw", url.Values{"drawMulti": {strconv.Itoa(multi)}})
			if err != nil {
				return nil, fmt.Errorf("已转 %d 次：%w", drawn, err)
			}
			id, err := strconv.Atoi(idString(body["id"]))
			if err != nil || id <= 0 {
				return nil, fmt.Errorf("已转 %d 次，本次未返回有效转盘结果", drawn)
			}
			drawn++
			results[strconv.Itoa(id)]++
			energy, ok = body["energy"].(float64)
			if !ok {
				return nil, fmt.Errorf("已转 %d 次，未返回剩余能量", drawn)
			}
			if id == 3 || id == 10 {
				if autoEvents {
					done, e := resolveDrawEvent(ctx, session, id, body, mode == "1")
					events += done
					if e != nil {
						return nil, fmt.Errorf("已转 %d 次，已完成 %d 次事件，暂停并请进游戏核对：%w", drawn, events, e)
					}
				} else {
					reason = "请在游戏中处理偷取事件"
					if id == 3 {
						reason = "请在游戏中处理攻击事件"
						if mode == "1" {
							reason = "已转到攻击任务，请在游戏中完成"
						}
					}
					break
				}
			}
			if err := claimDrawBonuses(ctx, body, optional); err != nil {
				return nil, fmt.Errorf("已转 %d 次，附加奖励中断：%w", drawn, err)
			}
			// Legacy drawReal stops after the first resolved attack in
			// task mode, even if the caller requested more spins.
			if mode == "1" && id == 3 {
				break
			}
		}
		var rewards *DrawRewards
		if reason == "" {
			if energy <= 5 || mode == "1" && results["3"] > 0 {
				for _, cmd := range []string{"getFreeEnergy", "autoFriendEnergy"} {
					if err := optional(cmd, nil); err != nil {
						warnings = append(warnings, err.Error())
						break
					}
				}
			}
			r := reviewDraw(ctx, session, true, true)
			if opts.HelpBox && energy <= 5 && drawn > 0 {
				msg, e := helpEnergyBox(ctx, session)
				if e != nil {
					warnings = append(warnings, "好友礼盒："+e.Error())
				} else {
					boxHelp = msg
				}
			}
			rewards = &r
			if err := r.OutcomeError(); err != nil {
				warnings = append(warnings, err.Error())
			}
		} else if err := islandActionRestore(ctx, session); err != nil {
			warnings = append(warnings, err.Error())
		}
		if reason == "" && mode == "1" && results["3"] > 0 {
			reason = "已完成攻击事件，任务模式停止转盘"
		}
		return map[string]any{"pet_upgrades": petUpgrades, "box_help": boxHelp, "draw_rewards": rewards, "drawn": drawn, "events_completed": events, "draw_multi": multi, "energy_after_draw": energy, "results": results, "reason": reason, "warnings": warnings}, nil
	}
}
