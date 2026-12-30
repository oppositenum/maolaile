package feature

import (
	"context"
	"fmt"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func CheckOnline(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s)
	if err != nil {
		return nil, err
	}
	if uid := idString(data["uid"]); uid != "" && uid != s.Account.ID {
		return nil, fmt.Errorf("区服账号不一致")
	}
	if data["star"] == nil && data["energy"] == nil {
		return nil, fmt.Errorf("未返回有效游戏状态")
	}
	return map[string]any{"id": s.Account.ID, "online": true, "energy": reportNumber(data["energy"]), "star": reportNumber(data["star"])}, nil
}

func MiningStatus(ctx context.Context, s runtime.Session) (any, error) {
	data, err := mineData(ctx, s)
	if err != nil {
		return nil, err
	}
	inv, err := mineAmounts(data["miningItems"])
	if err != nil {
		return nil, err
	}
	result := map[string]any{"score": inv.Score, "tools": inv}
	mine, _ := data["mine"].(map[string]any)
	if inv.Score == 0 && len(asList(mine["grids"])) == 0 {
		result["reason"] = "尚未开矿"
		return result, nil
	}
	board, err := readBoard(data)
	if err != nil {
		result["reason"] = err.Error()
		return result, nil
	}
	plan := board.choose()
	if plan.item == 0 {
		result["reason"] = "当前没有可选位置"
	} else {
		result["choice"] = fmt.Sprintf("%d-%d-%d", plan.item, plan.column, plan.row)
		result["estimated_hits"] = plan.hits
	}
	return result, nil
}

func BeachStatus(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "beach", "beachItems")
	if err != nil {
		return nil, err
	}
	items, _ := data["beachItems"].(map[string]any)
	beach, _ := data["beach"].(map[string]any)
	out := map[string]any{"beach_items_182": reportNumber(items["182"])}
	if end := reportNumber(beach["endTime"]); end != nil && *end > 0 {
		out["next"] = time.UnixMilli(*end).Add(2 * time.Second)
	}
	if len(asList(beach["grids"])) != 5 {
		out["reason"] = "当前没有完整海滩棋盘"
		return out, nil
	}
	own, help := 0, 0
	for _, row := range asList(beach["grids"]) {
		if len(asList(row)) != 5 {
			return nil, fmt.Errorf("海滩网格列数异常")
		}
		for _, raw := range asList(row) {
			cell, _ := raw.(map[string]any)
			switch idString(cell["uid"]) {
			case "", "0":
			case s.Account.ID:
				own++
			default:
				help++
			}
		}
	}
	out["used"] = own
	out["helped"] = help
	out["remaining"] = 25 - own - help
	out["need_help"] = max(0, 5-help)
	return out, nil
}

func MailStatus(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	data, err := call(ctx, s, "getMailList", nil)
	if err != nil {
		return nil, err
	}
	mails, ok := data["mailList"].([]any)
	if !ok {
		return nil, fmt.Errorf("未返回邮件列表")
	}
	return map[string]any{"count": len(mails), "mail_energy": mailEnergy(mails)}, nil
}
