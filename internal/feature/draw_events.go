package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// The game can chain several events onto a single draw. Only advance on a
// confirmed result, never replay an ambiguous write.
func resolveDrawEvent(ctx context.Context, s runtime.Session, id int, body map[string]any, task bool) (int, error) {
	maxSteps := 8
	if id == 10 {
		// drawReal takes one initial slot and at most five follow-ups.
		maxSteps = 6
	}
	for step := 0; step < maxSteps; step++ {
		delay := time.Second
		if step > 0 {
			delay = 200 * time.Millisecond
		}
		if err := islandPause(ctx, delay); err != nil {
			return step, err
		}
		var err error
		if id == 10 {
			slots := asList(body["stealData"])
			if len(slots) == 0 {
				return step, fmt.Errorf("未返回偷取目标")
			}
			idx := min(1, len(slots)-1)
			for i, item := range slots {
				slot, _ := item.(map[string]any)
				if idString(slot["rich"]) == "1" {
					idx = i
					break
				}
			}
			body, err = islandCall(ctx, s, "steal", url.Values{"idx": {strconv.Itoa(idx)}})
			if err != nil {
				return step, err
			}
			if body["addGold"] == nil && len(asList(body["stealResult"])) == 0 {
				return step, fmt.Errorf("偷取结果不明确")
			}
			if len(asList(body["stealData"])) == 0 {
				return step + 1, nil
			}
		} else {
			original, _ := body["attackData"].(map[string]any)
			target := drawTarget(original, "0")
			if task {
				choice, e := taskTarget(ctx, s)
				if e != nil {
					return step, e
				}
				if choice != nil {
					target = choice
				}
			}
			if target == nil || target.Get("targetUid") == s.Account.ID {
				return step, fmt.Errorf("未返回有效攻击目标")
			}
			body, err = attackDrawTarget(ctx, s, target)
			if err != nil {
				return step, err
			}
			if body["addGold"] == nil {
				return step, fmt.Errorf("攻击结果不明确")
			}
			if body["attackData"] == nil {
				return step + 1, nil
			}
		}
	}
	return maxSteps, fmt.Errorf("连续事件达到 %d 次，请在游戏中检查", maxSteps)
}

// The legacy attackIsland path alternates the friend and revenge types
// for the same target. Only switch after an explicit business rejection.
func attackDrawTarget(ctx context.Context, s runtime.Session, target url.Values) (map[string]any, error) {
	data, err := islandCall(ctx, s, "attack", target)
	if err == nil || data["addGold"] != nil || data["attackData"] != nil {
		return data, err
	}
	code := reportNumber(data["error"])
	if code == nil || *code <= 0 || *code >= 10000 {
		return data, err
	}
	switch target.Get("type") {
	case "2":
		target.Set("type", "5")
	case "5":
		target.Set("type", "2")
	default:
		return data, err
	}
	return islandCall(ctx, s, "attack", target)
}

func drawTarget(data map[string]any, kind string) url.Values {
	uid := idString(data["uid"])
	if n, err := strconv.ParseInt(uid, 10, 64); err != nil || n <= 0 {
		return nil
	}
	island, _ := data["island"].(map[string]any)
	for i := 1; i <= 5; i++ {
		key := strconv.Itoa(i)
		building, _ := island[key].(map[string]any)
		if lv := reportNumber(building["lv"]); lv != nil && *lv > 0 {
			return url.Values{"type": {kind}, "targetUid": {uid}, "building": {key}}
		}
	}
	return nil
}

func taskTarget(ctx context.Context, s runtime.Session) (url.Values, error) {
	list, err := rankList(ctx, s, "getAttackEnemyList", "enemys", nil)
	if err != nil {
		return nil, err
	}
	for _, priority := range []bool{true, false} {
		for _, item := range list {
			row, _ := item.(map[string]any)
			if (idString(row["isPolice"]) == "1") != priority || idString(row["empty"]) != "0" {
				continue
			}
			uid := idString(row["uid"])
			if n, e := strconv.ParseInt(uid, 10, 64); e != nil || n <= 0 || uid == s.Account.ID {
				continue
			}
			visit, e := islandCall(ctx, s, "visitIsland", url.Values{"targetUid": {uid}})
			if e != nil {
				return nil, e
			}
			kind := "2"
			if priority {
				kind = "3"
			} else if friend, _ := visit["isFriend"].(bool); friend {
				kind = "5"
			}
			if target := drawTarget(map[string]any{"uid": uid, "island": visit["island"]}, kind); target != nil {
				return target, nil
			}
		}
	}
	return nil, nil
}

// The old drawReal awards are attached to the draw receipt, not the
// subsequent steal or attack. Only request items the game actually offered.
func claimDrawBonuses(ctx context.Context, body map[string]any, optional func(string, url.Values) error) error {
	for _, key := range []string{"getRichmanDice", "getFirewood", "shareMulti", "getLabaId"} {
		n := reportNumber(body[key])
		if n == nil || *n <= 0 {
			continue
		}
		item := *n
		switch key {
		case "getRichmanDice", "getFirewood":
			if *n != 1 {
				continue
			}
			item = 75
			if key == "getFirewood" {
				item = 97
			}
		}
		if key != "getLabaId" {
			if err := islandPause(ctx, time.Second); err != nil {
				return err
			}
		}
		if err := drawShare(optional); err != nil {
			return err
		}
		if key == "shareMulti" {
			if err := optional("getDayShareGold", nil); err != nil {
				return err
			}
		} else if err := optional("getShareDrawDice", url.Values{"share": {"1"}, "itemId": {strconv.FormatInt(item, 10)}}); err != nil {
			return err
		}
	}
	return nil
}
