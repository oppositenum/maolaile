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

type DailyReceipt struct {
	Claimed   int      `json:"claimed"`
	Already   int      `json:"already_claimed"`
	Pending   []string `json:"pending,omitempty"`
	Available []string `json:"available,omitempty"`
	Errors    []string `json:"task_errors,omitempty"`
	Gifts     []string `json:"gift_notes,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

func (r DailyReceipt) OutcomeError() error {
	if len(r.Errors) > 0 {
		return fmt.Errorf("每日任务已领 %d，异常 %d 项：%s", r.Claimed, len(r.Errors), r.Errors[0])
	}
	return nil
}

// The slot key is the award parameter. The task id, which may be different,
// describes the objective. A zero award flag alone does not mean completion.
type objective struct {
	label   string
	minimum int64
}

var objectives = map[string]objective{
	"1": {"邀请", 3}, "2": {"邀请", 6}, "3": {"转盘", 50}, "4": {"转盘", 100},
	"5": {"攻击", 3}, "6": {"攻击", 8}, "7": {"偷取", 2}, "8": {"偷取", 5},
	"9": {"赠送能量", 1}, "11": {"建造", 1}, "12": {"建造", 5}, "13": {"使用零食", 1},
	"14": {"使用爱心", 1}, "15": {"使用爱心", 2}, "16": {"收取存钱罐", 1},
	"17": {"打自己龙", 5}, "18": {"打自己龙", 10}, "19": {"助战", 0}, "20": {"助战", 0},
	"21": {"消耗金币", 1000000}, "22": {"消耗金币", 3000000}, "23": {"赠送拼图", 1},
}

type dailySlot struct {
	id      string
	done    int64
	claimed bool
}

func parseDailySlot(slot string, raw any) (dailySlot, error) {
	task, _ := raw.(map[string]any)
	flag, n := reportNumber(task["a"]), reportNumber(task["do"])
	id := idString(task["id"])
	if flag == nil || n == nil || id == "" || *n < 0 || (*flag != 0 && *flag != 1) {
		return dailySlot{}, fmt.Errorf("任务位 %s 数据不完整", slot)
	}
	return dailySlot{id: id, done: *n, claimed: *flag == 1}, nil
}

func dailyTasks(ctx context.Context, s runtime.Session) (map[string]any, error) {
	body, err := islandCall(ctx, s, "getDayTasksInfo", nil)
	if err != nil {
		return nil, err
	}
	tasks, ok := body["tasks"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回每日任务列表")
	}
	return tasks, nil
}
func DailyProgress(ctx context.Context, s runtime.Session) (any, error) {
	return runDaily(ctx, s, false)
}
func ClaimDailyTasks(ctx context.Context, s runtime.Session) (any, error) {
	return runDaily(ctx, s, true)
}

func (r *DailyReceipt) gifts(ctx context.Context, s runtime.Session) error {
	return r.giftSteps(ctx, s, true, true)
}
func (r *DailyReceipt) giftSteps(ctx context.Context, s runtime.Session, claim, activate bool) error {
	for _, cmd := range []string{"dayGetGiftBoxAward", "activateDayTaskGift"} {
		if cmd == "dayGetGiftBoxAward" && !claim || cmd == "activateDayTaskGift" && !activate {
			continue
		}
		resp, err := call(ctx, s, cmd, nil)
		if err != nil {
			return err
		}
		if err = islandError(cmd, resp); err != nil {
			r.Gifts = append(r.Gifts, err.Error())
			if resp == nil {
				return err
			}
		} else if cmd == "dayGetGiftBoxAward" {
			r.Gifts = append(r.Gifts, "礼盒领取请求已受理")
		} else {
			r.Gifts = append(r.Gifts, "礼盒激活请求已受理")
		}
	}
	return nil
}

func runDaily(ctx context.Context, s runtime.Session, claim bool) (DailyReceipt, error) {
	return dailyAwards(ctx, s, claim, claim)
}

func dailyAwards(ctx context.Context, s runtime.Session, claim, withGifts bool) (DailyReceipt, error) {
	var r DailyReceipt
	if err := requireZone(s); err != nil {
		return r, err
	}
	tasks, err := dailyTasks(ctx, s)
	if err != nil {
		return r, err
	}
	// A separate query after writes verifies the change in the actual award flag.
	submitted := map[string]string{}
	for _, slot := range slices.Sorted(maps.Keys(tasks)) {
		task, err := parseDailySlot(slot, tasks[slot])
		if err != nil {
			r.Errors = append(r.Errors, err.Error())
			continue
		}
		if task.claimed {
			r.Already++
			continue
		}
		id := task.id
		obj, known := objectives[id]
		if !known {
			obj.label = "任务 " + id
		}
		label := fmt.Sprintf("%s %d", obj.label, task.done)
		if obj.minimum > 0 {
			label += "/" + strconv.FormatInt(obj.minimum, 10)
		}
		if task.done == 0 || task.done < obj.minimum {
			r.Pending = append(r.Pending, label)
			continue
		}
		if !claim {
			if obj.minimum == 0 {
				r.Pending = append(r.Pending, label+"（门槛未知）")
			} else {
				r.Available = append(r.Available, label)
			}
			continue
		}
		reply, e := call(ctx, s, "getDayTaskAward", url.Values{"type": {slot}})
		if e != nil || reply == nil {
			r.Errors = append(r.Errors, label+" 领取回执未确认，已停止")
			break
		}
		if idString(reply["error"]) == "98" {
			r.Pending = append(r.Pending, label+"（当前不可领，98）")
			continue
		}
		if e = islandError("getDayTaskAward", reply); e != nil {
			r.Errors = append(r.Errors, label+" "+e.Error())
			continue
		}
		submitted[slot] = label
	}
	if len(submitted) > 0 {
		after, e := dailyTasks(ctx, s)
		for _, slot := range slices.Sorted(maps.Keys(submitted)) {
			current, _ := after[slot].(map[string]any)
			prior, _ := tasks[slot].(map[string]any)
			if e == nil && idString(current["id"]) == idString(prior["id"]) && idString(current["a"]) == "1" {
				r.Claimed++
			} else {
				r.Errors = append(r.Errors, submitted[slot]+" 领取未确认")
			}
		}
	}
	if claim && withGifts && len(r.Errors) == 0 {
		if e := r.gifts(ctx, s); e != nil {
			r.Errors = append(r.Errors, "每日礼盒："+e.Error())
		}
	}
	if claim && r.Claimed == 0 && len(r.Errors) == 0 {
		r.Reason = "当前没有可领取的每日任务"
	}

	return r, nil
}
