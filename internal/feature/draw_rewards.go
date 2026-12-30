package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// A clear bit is not proof of eligibility. Only a change in the game's
// award flags can confirm a new rebate. Never infer a threshold from energy.
type DrawRewards struct {
	Daily   DailyReceipt `json:"personal"`
	Guild   *TaskReport  `json:"guild,omitempty"`
	Energy  *int64       `json:"spent_energy"`
	Rebates []string     `json:"rebates"`
	Box     string       `json:"box,omitempty"`
	Mine    string       `json:"mine,omitempty"`
	Issues  []string     `json:"issues,omitempty"`
}

func (r DrawRewards) OutcomeError() error {
	if len(r.Issues) > 0 {
		return fmt.Errorf("转盘奖励复核异常：%s", r.Issues[0])
	}
	return r.Daily.OutcomeError()
}

func DrawRewardAction(claim bool) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if err := requireZone(s); err != nil {
			return nil, err
		}
		return reviewDraw(ctx, s, claim, false), nil
	}
}

// Match DrawH order. A repair request must not spin or change companions.
func reviewDraw(ctx context.Context, s runtime.Session, claim, restore bool) (r DrawRewards) {
	restoreCompanion := func() {
		if claim && restore && ctx.Err() == nil {
			restore = false
			if e := islandActionRestore(ctx, s); e != nil {
				r.Issues = append(r.Issues, e.Error())
			}
		}
	}
	defer restoreCompanion()
	daily, err := dailyAwards(ctx, s, claim, false)
	r.Daily = daily
	if err != nil {
		r.Issues = append(r.Issues, "个人任务："+err.Error())
		return r
	}
	if err = r.rebates(ctx, s, claim); err != nil {
		r.Issues = append(r.Issues, "返利："+err.Error())
		return r
	}
	info, e := islandCall(ctx, s, "getDayTasksInfo", nil)
	if e != nil {
		r.Issues = append(r.Issues, "礼盒状态未确认")
		return r
	}
	box, _ := info["giftBox"].(map[string]any)
	active := idString(box["activate"]) == "1"
	received := idString(box["a"]) == "1"
	if received {
		r.Box = "此前已领"
	} else if active {
		r.Box = "已激活，尚未领取"
		if when := reportNumber(box["time"]); when != nil && *when > 0 {
			r.Box += "，服务器时间 " + time.UnixMilli(*when).Format("01-02 15:04")
		}
	} else {
		r.Box = "未确认激活"
	}
	if claim {
		reply, e := call(ctx, s, "collectMineGold", nil)
		if e != nil || len(reply) == 0 {
			r.Issues = append(r.Issues, "收矿金回执不明，已停止")
			return r
		}
		if e = islandError("收矿金", reply); e != nil {
			r.Mine = e.Error()
		} else {
			r.Mine = "请求已受理"
		}
		if e = r.Daily.giftSteps(ctx, s, !received, !active && !received); e != nil {
			r.Issues = append(r.Issues, "礼盒："+e.Error())
			return r
		}
		if !received {
			after, e := islandCall(ctx, s, "getDayTasksInfo", nil)
			if e != nil {
				r.Issues = append(r.Issues, "礼盒复查失败")
			} else {
				updated, _ := after["giftBox"].(map[string]any)
				if idString(updated["a"]) == "1" {
					r.Box = "本次已领"
				} else if !active && idString(updated["activate"]) == "1" {
					r.Box = "本次已激活，尚未领"
				}
			}
		}
		restoreCompanion()
	}
	if s.Account.FamilyID != "" && s.Account.FamilyID != "0" {
		v, e := reportTasks(ctx, s, claim)
		if e != nil {
			r.Issues = append(r.Issues, "公会任务："+e.Error())
		}
		if guild, ok := v.(TaskReport); ok {
			r.Guild = &guild
		}
	}
	return r
}
func islandActionRestore(ctx context.Context, s runtime.Session) error {
	_, err := islandCall(ctx, s, "followCompanion", url.Values{"id": {"1"}})
	return err
}

func (r *DrawRewards) rebates(ctx context.Context, s runtime.Session, claim bool) error {
	state, err := reportState(ctx, s, "elevenEnergyPrizeFlag", "elevenEnergy")
	if err != nil {
		return err
	}
	r.Energy = reportNumber(state["elevenEnergy"])
	flags := reportNumber(state["elevenEnergyPrizeFlag"])
	if flags == nil || *flags < 0 {
		r.Rebates = append(r.Rebates, "未返回返利标记，跳过该项")
		return nil
	}
	var submitted int64
	for i := 1; i <= 4; i++ {
		bit := int64(1) << (i - 1)
		label := strconv.Itoa(i) + " 档"
		switch {
		case *flags&bit != 0:
			r.Rebates = append(r.Rebates, label+"此前已领")
		case !claim:
			r.Rebates = append(r.Rebates, label+"未领，资格未确认")
		default:
			reply, e := call(ctx, s, "getElevenEnergyPrize", url.Values{"id": {strconv.Itoa(i)}})
			if e != nil || len(reply) == 0 {
				return fmt.Errorf("%s回执不明，已停止", label)
			}
			if err := islandError(label, reply); err != nil {
				r.Rebates = append(r.Rebates, err.Error())
				continue
			}
			submitted |= bit
			r.Rebates = append(r.Rebates, label+"受理，待复核")
		}
	}
	if submitted == 0 {
		return nil
	}
	after, err := reportState(ctx, s, "elevenEnergyPrizeFlag")
	if err != nil {
		return err
	}
	verified := reportNumber(after["elevenEnergyPrizeFlag"])
	for i := range r.Rebates {
		bit := int64(1) << i
		if submitted&bit == 0 {
			continue
		}
		if verified != nil && *verified >= 0 && *verified&bit != 0 {
			r.Rebates[i] = strconv.Itoa(i+1) + " 档本次已领"
		} else {
			r.Issues = append(r.Issues, fmt.Sprintf("返利第 %d 档未确认到账", i+1))
		}
	}
	return nil
}
