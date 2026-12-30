package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type SignCheck struct {
	missing                 int64
	Pending                 bool
	Guild, Personal, Prizes bool
	Submitted               int
	Notes                   []string
}

func (r SignCheck) Complete() bool { return r.Guild && r.Personal && r.Prizes }
func (r SignCheck) LogDetail() string {
	if r.Pending {
		return "个人与公会已签到，奖励待领，将继续复查：" + strings.Join(r.Notes, "、")
	}
	var pending []string
	if !r.Guild {
		pending = append(pending, "公会签到")
	}
	if !r.Personal {
		pending = append(pending, "个人签到")
	}
	if !r.Prizes {
		pending = append(pending, "公会签到奖励")
	}
	if len(pending) == 0 {
		return "已复核公会签到、个人签到和三档奖励"
	}
	return "尚未确认：" + strings.Join(pending, "、") + " " + strings.Join(r.Notes, "、")
}
func (r SignCheck) OutcomeError() error {
	if !r.Complete() && !r.Pending {
		return fmt.Errorf("%s", r.LogDetail())
	}
	return nil
}

func attendance(ctx context.Context, s runtime.Session) (SignCheck, error) {
	var r SignCheck
	fields := []string{"uid", "isSignToday"}
	guild := s.Account.FamilyID != "" && s.Account.FamilyID != "0"
	if guild {
		fields = append(fields, "familyId", "isFamilySign", signFlagKey)
	}
	state, e := reportState(ctx, s, fields...)
	if e != nil {
		return r, e
	}
	if idString(state["uid"]) != s.Account.ID || (guild && idString(state["familyId"]) != s.Account.FamilyID) {
		return r, fmt.Errorf("账号或公会已变化，跳过补签")
	}
	personal := idString(state["isSignToday"])
	if personal != "0" && personal != "1" {
		return r, fmt.Errorf("个人签到状态未知")
	}
	r.Personal = personal == "1"
	if !guild {
		r.Guild = true
		r.Prizes = true
		return r, nil
	}
	signed := idString(state["isFamilySign"])
	flags, ok := signFlags(state)
	if signed != "0" && signed != "1" || !ok {
		return r, fmt.Errorf("公会签到或奖励标记未知")
	}
	r.Guild = signed == "1"
	r.missing = 7 &^ flags
	r.Prizes = r.missing == 0
	return r, nil
}

// Retry only server-confirmed gaps. Never replay chat, shop, wheel or sharing.
func RetrySign(ctx context.Context, s runtime.Session) (any, error) {
	before, e := attendance(ctx, s)
	if e != nil || before.Complete() {
		return before, e
	}
	var receipt SignReceipt
	if !before.Guild {
		if _, e = receipt.step(ctx, s, "公会补签", "familySign", nil); e != nil {
			return before, e
		}
	}
	if !before.Personal {
		if _, e = receipt.step(ctx, s, "个人补签", "sign", nil); e != nil {
			return before, e
		}
	}
	if !before.Prizes {
		if e = receipt.claimTiers(ctx, s); e != nil {
			return before, e
		}
	}
	after, e := attendance(ctx, s)
	// Code 349 only describes a refused tier here. Do not infer a threshold
	// or treat pending rewards as claimed. Other rejections remain errors.
	after.Pending = e == nil && after.Guild && after.Personal && after.missing != 0 && after.missing&^receipt.pendingTiers == 0 && len(receipt.Issues) == 0
	after.Submitted = receipt.Steps
	after.Notes = append(receipt.Notes, receipt.Issues...)
	return after, e
}

// Revisit newly earned tasks without repeating the actions that earned them.
func RetryDaily(ctx context.Context, s runtime.Session) (any, error) {
	r, e := dailyAwards(ctx, s, true, false)
	if e != nil || len(r.Errors) > 0 {
		return r, e
	}
	info, e := islandCall(ctx, s, "getDayTasksInfo", nil)
	if e != nil {
		return r, e
	}
	box, _ := info["giftBox"].(map[string]any)
	if idString(box["a"]) == "0" {
		switch idString(box["activate"]) {
		case "0":
			e = r.giftSteps(ctx, s, false, true)
		case "1":
			if when := reportNumber(box["time"]); when != nil && *when <= time.Now().UnixMilli() {
				e = r.giftSteps(ctx, s, true, false)
			}
		}
	}
	return r, e
}
func (r DailyReceipt) LogDetail() string {
	return fmt.Sprintf("个人任务新领 %d 项，此前已领 %d 项，未完成 %d 项", r.Claimed, r.Already, len(r.Pending))
}

// ScheduledShovels remembers accepted indices within this account's run.
// The manual cooperative action keeps its original count response.
func ScheduledShovels() runtime.Action {
	var accepted [3]bool
	return func(ctx context.Context, s runtime.Session) (any, error) {
		var missing []string
		for i, done := range accepted {
			if done {
				continue
			}
			reply, e := call(ctx, s, "getHelpItem", url.Values{"type": {"1"}, "index": {strconv.Itoa(i)}})
			if e != nil {
				return nil, e
			}
			if reply == nil || (reply["error"] != nil && idString(reply["error"]) != "0") {
				missing = append(missing, strconv.Itoa(i+1))
				continue
			}
			accepted[i] = true
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("铲子第 %s 档未受理", strings.Join(missing, "、"))
		}
		return 3, nil
	}
}
