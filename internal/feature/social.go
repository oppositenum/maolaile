package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func FriendRequests(ctx context.Context, s runtime.Session) (any, error) {
	list, e := rankList(ctx, s, "getApplyList", "applyList", nil)
	if e != nil {
		return nil, e
	}
	names := []string{}
	for _, raw := range list {
		row, _ := raw.(map[string]any)
		id := idString(row["uid"])
		if n, e := strconv.ParseUint(id, 10, 64); e != nil || n == 0 {
			return nil, fmt.Errorf("好友申请缺少账号")
		}
		name, _ := row["nickname"].(string)
		names = append(names, id+" "+name)
	}
	return map[string]any{"applications": names, "application_count": len(names)}, nil
}

func ApproveFriends(raw string) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		ids, e := rankedPlayers(ctx, s, "getApplyList", "applyList")
		if e != nil {
			return nil, e
		}
		if raw != "all" {
			if !slices.Contains(ids, raw) {
				return nil, fmt.Errorf("请选择当前申请列表中的账号")
			}
			ids = []string{raw}
		}
		for i, id := range ids {
			if e = accepted(ctx, s, "confirmFriend", url.Values{"fuid": {id}}); e != nil {
				return nil, fmt.Errorf("已提交 %d 人：%w", i, e)
			}
		}
		after, e := rankedPlayers(ctx, s, "getApplyList", "applyList")
		if e != nil {
			return nil, fmt.Errorf("已提交 %d 人，未能复核", len(ids))
		}
		for _, id := range ids {
			if slices.Contains(after, id) {
				return nil, fmt.Errorf("账号 %s 仍在申请列表中", id)
			}
		}
		return map[string]any{"completed": len(ids)}, nil
	}
}

func DonationList(ctx context.Context, s runtime.Session) (any, error) {
	list, e := rankList(ctx, s, "getFamilyDonateList", "donateList", nil)
	if e != nil {
		return nil, e
	}
	out := []string{}
	for _, v := range list {
		row, _ := v.(map[string]any)
		n := reportNumber(row["itemId"])
		if n != nil && *n >= 83 && *n <= 91 {
			out = append(out, fmt.Sprintf("拼图 %d · 请求 %s", *n-82, idString(row["id"])))
		}
	}
	return map[string]any{"donation_requests": out, "donation_count": len(out)}, nil
}

func DrawCompanion(ctx context.Context, s runtime.Session) (any, error) {
	before, e := companionLevels(ctx, s)
	if e != nil {
		return nil, e
	}
	if len(before) >= 4 {
		return map[string]any{"reason": "已拥有至少四只宠物，跳过抽取"}, nil
	}
	if e = accepted(ctx, s, "drawCompanion", nil); e != nil {
		return nil, e
	}
	after, e := companionLevels(ctx, s)
	if e != nil {
		return nil, e
	}
	if len(after) <= len(before) {
		return nil, fmt.Errorf("抽取后宠物数量未增加，未重复抽取")
	}
	return map[string]any{"companion_count": len(after)}, nil
}
