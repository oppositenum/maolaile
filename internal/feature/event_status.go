package feature

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func eventCounter(raw any) *int64 {
	n := reportNumber(raw)
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

// EventStatus reads only an account state snapshot. Missing events and counts
// must remain distinct from confirmed empty inventories. A positive quantity
// cannot establish that a seasonal action is currently accepted by the server.
func EventStatus(ctx context.Context, s runtime.Session) (any, error) {
	fields := append([]string{"richmanDice", "beachItems", "riceCake", "xmas", "gemList"}, rotationFields[:]...)
	data, err := reportState(ctx, s, fields...)
	if err != nil {
		return nil, err
	}
	if uid := idString(data["uid"]); uid != "" && uid != s.Account.ID {
		return nil, fmt.Errorf("活动状态与当前账号不一致")
	}
	beach, _ := data["beachItems"].(map[string]any)
	result := map[string]any{
		"rotation": readRotation(data),
		"note":     "库存仅表示持有数量，实际开放时间与使用限制以游戏服为准。",
	}
	unavailable := []string{}
	for _, item := range []struct {
		label, key, action string
		raw                any
	}{
		{"乐园骰子", "richman_dice", "can_throw_dice", data["richmanDice"]},
		{"海滩铲子", "beach_items_182", "can_shovel", beach["182"]},
		{"夹子", "clamp", "", data["clamp"]},
		{"糖果炮弹", "snowball", "", data["snowball"]},
		{"柴火", "firewood", "", data["firewood"]},
	} {
		n := eventCounter(item.raw)
		result[item.key] = n
		if n == nil {
			unavailable = append(unavailable, item.label)
		}
		if item.action != "" {
			result[item.action] = nil
			if n != nil {
				result[item.action] = *n > 0
			}
		}
	}
	resources := []string{}
	for _, group := range []struct {
		name, key   string
		first, last int
	}{
		{"骰子活动材料", "xmas", 70, 74},
		{"海滩材料", "beachItems", 176, 181},
		{"汤圆", "riceCake", 98, 102},
		{"小岛寻宝", "gemList", 25, 30},
		{"糖果", "sugarItems", 17, 22},
		{"挖矿", "miningItems", 184, 187},
	} {
		inv, _ := data[group.key].(map[string]any)
		var items []string
		for i := group.first; i <= group.last; i++ {
			id := strconv.Itoa(i)
			count := eventCounter(inv[id])
			if count == nil {
				continue
			}
			name := reportItem(id)
			if gem, ok := gemIDs[id]; ok {
				name = gem
			}
			items = append(items, fmt.Sprintf("%s × %d", name, *count))
		}
		if len(items) == 0 {
			unavailable = append(unavailable, group.name)
			continue
		}
		resources = append(resources, group.name+"　"+strings.Join(items, "、"))
	}
	result["resources"] = resources
	result["unavailable"] = unavailable
	return result, ctx.Err()
}
