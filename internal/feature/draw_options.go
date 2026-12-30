package feature

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// DrawOptions are request scoped. Implicit draws (e.g. wanted targets)
// never inherit a previous request's spending or social actions.
type DrawOptions struct {
	EnergyTarget          int
	DrawPet, ActivatePets bool
	UpgradePets           bool
	HelpBox               bool
}

func companionLevels(ctx context.Context, s runtime.Session) (map[string]any, error) {
	data, e := reportState(ctx, s, "companionList")
	if e != nil {
		return nil, e
	}
	list, ok := data["companionList"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回宠物列表")
	}
	return list, nil
}

func upgradePets(ctx context.Context, s runtime.Session) (int, error) {
	list, e := companionLevels(ctx, s)
	if e != nil {
		return 0, e
	}
	count := 0
	for _, id := range slices.Sorted(maps.Keys(list)) {
		if n, e := strconv.Atoi(id); e != nil || n < 1 {
			continue
		}
		for {
			pet, _ := list[id].(map[string]any)
			lv, exp, need := reportNumber(pet["lv"]), reportNumber(pet["exp"]), reportNumber(pet["lvUpExp"])
			if lv == nil || *lv < 0 || *lv >= 20 || exp == nil || need == nil || *need < 0 || *exp <= *need {
				break
			}
			if _, e = islandCall(ctx, s, "companionUp", url.Values{"id": {id}}); e != nil {
				return count, e
			}
			list, e = companionLevels(ctx, s)
			if e != nil {
				return count, e
			}
			updated, _ := list[id].(map[string]any)
			next := reportNumber(updated["lv"])
			if next == nil || *next <= *lv {
				return count, fmt.Errorf("宠物 %s 升级未确认，停止升级", id)
			}
			count++
		}
	}
	return count, nil
}

func helpEnergyBox(ctx context.Context, s runtime.Session) (string, error) {
	friends, e := rankList(ctx, s, "friendsRank", "friends", nil)
	if e != nil {
		return "", e
	}
	seen := map[string]bool{}
	for _, raw := range friends {
		friend, _ := raw.(map[string]any)
		uid := idString(friend["uid"])
		if n, err := strconv.ParseUint(uid, 10, 64); err != nil || n == 0 || uid == s.Account.ID || seen[uid] || idString(friend["hasHelp"]) != "0" {
			continue
		}
		seen[uid] = true
		body, err := islandCall(ctx, s, "helpEraseGiftBoxTime", url.Values{"fuid": {uid}})
		if err != nil {
			if code := reportNumber(body["error"]); code != nil && *code > 0 && *code < 10000 {
				continue
			}
			return "", err
		}
		if len(body) == 0 {
			return "", fmt.Errorf("好友礼盒回执为空，未继续尝试")
		}
		return "已受理 1 次", nil
	}
	return "无可受理的好友", nil
}

func activateDrawPets(ctx context.Context, s runtime.Session) error {
	list, e := companionLevels(ctx, s)
	if e != nil {
		return e
	}
	for _, id := range []string{"1", "2"} {
		p, _ := list[id].(map[string]any)
		lv, left := reportNumber(p["lv"]), reportNumber(p["activeDuration"])
		if left == nil || *left < 0 {
			continue
		}
		if (id == "1" && *left < 1800000) || (id == "2" && lv != nil && *lv == 20 && *left == 0) {
			if e := accepted(ctx, s, "companionActive", url.Values{"id": {id}}); e != nil {
				return e
			}
		}
	}
	return nil
}
