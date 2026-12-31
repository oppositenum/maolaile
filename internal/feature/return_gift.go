package feature

import (
	"context"
	"fmt"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type ReturnGiftResult struct {
	Status string `json:"return_gift"`
}

func (r ReturnGiftResult) LogDetail() string { return "回归礼物 · " + r.Status }

func returnGiftState(ctx context.Context, s runtime.Session) (eligible, claimed bool, err error) {
	d, err := reportState(ctx, s, "uid", "isBack", "isGetBackPrize")
	if err != nil {
		return false, false, err
	}
	back, bok := d["isBack"].(float64)
	got, gok := d["isGetBackPrize"].(float64)
	if idString(d["uid"]) != s.Account.ID || !bok || !gok || (back != 0 && back != 1) || (got != 0 && got != 1) {
		return false, false, fmt.Errorf("未确认账号或回归礼物状态")
	}
	return back == 1, got == 1, nil
}

// ClaimReturnGift checks the server flag again even if the write timed out.
// A lost reply must never trigger a second claim in the same run.
func ClaimReturnGift(ctx context.Context, s runtime.Session) (any, error) {
	eligible, claimed, err := returnGiftState(ctx, s)
	if err != nil {
		return nil, err
	}
	if claimed {
		return ReturnGiftResult{"此前已领"}, nil
	}
	if !eligible {
		return ReturnGiftResult{"无回归资格"}, nil
	}
	_, writeErr := islandCall(ctx, s, "getBackPrize", nil)
	_, confirmed, err := returnGiftState(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("回归礼物领取后未能复核：%w", err)
	}
	if confirmed {
		return ReturnGiftResult{"本次新领"}, nil
	}
	if writeErr != nil {
		return nil, writeErr
	}
	return nil, fmt.Errorf("游戏服仍未标记回归礼物已领取")
}
