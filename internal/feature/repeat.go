package feature

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func accepted(ctx context.Context, s runtime.Session, cmd string, args url.Values) error {
	if err := requireZone(s); err != nil {
		return err
	}
	body, err := call(ctx, s, cmd, args)
	if err != nil {
		return err
	}
	return islandError(cmd, body)
}

func FreeCannon(ctx context.Context, s runtime.Session) (any, error) {
	before, err := bossCannons(ctx, s)
	if err != nil {
		return nil, err
	}
	warnings := []string{}
	if err = drawShare(optionalGameCall(ctx, s, &warnings)); err != nil {
		return nil, err
	}
	reply, err := call(ctx, s, "getFreeBossCannon", nil)
	if err != nil {
		return nil, err
	}
	after, err := bossCannons(ctx, s)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"warnings": warnings, "claimed": after > before, "boss_cannon": after, "added": after - before}
	if code := reportNumber(reply["error"]); code != nil {
		result["reason"] = fmt.Sprintf("游戏服返回 %d", *code)
	}
	return result, nil
}

func share(ctx context.Context, s runtime.Session, noEnergy string) error {
	if err := accepted(ctx, s, "addDayTaskShareCnt", nil); err != nil {
		return err
	}
	return accepted(ctx, s, "getSharePrize", url.Values{"noEnergy": {noEnergy}})
}

func pauseAction(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func SixEnergy(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	warnings := []string{}
	optional := optionalGameCall(ctx, s, &warnings)
	accepted := 0
	for i := 0; i < 6; i++ {
		if i > 0 {
			if err := pauseAction(ctx, 600*time.Millisecond); err != nil {
				return nil, err
			}
		}
		if err := optional("addDayTaskShareCnt", nil); err != nil {
			return nil, err
		}
		before := len(warnings)
		if err := optional("getSharePrize", url.Values{"noEnergy": {"0"}}); err != nil {
			return nil, err
		}
		if len(warnings) == before {
			accepted++
		}
	}
	return map[string]any{"attempts": 6, "accepted_count": accepted, "warnings": warnings}, nil
}

// Draw bonuses are optional. A quota rejection does not cancel the spin,
// while transport failures and invalid sessions still stop the action.
func optionalGameCall(ctx context.Context, s runtime.Session, warnings *[]string) func(string, url.Values) error {
	return func(cmd string, args url.Values) error {
		data, err := islandCall(ctx, s, cmd, args)
		if err != nil {
			code := reportNumber(data["error"])
			if code == nil || *code <= 0 || *code >= 10000 {
				return err
			}
			*warnings = append(*warnings, err.Error())
		}
		return nil
	}
}

func drawShare(optional func(string, url.Values) error) error {
	if err := optional("addDayTaskShareCnt", nil); err != nil {
		return err
	}
	return optional("getSharePrize", url.Values{"noEnergy": {"1"}})
}

func PlayWheel(amount int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if amount <= 0 {
			return nil, fmt.Errorf("请指定正数转盘额度")
		}
		if err := requireZone(s); err != nil {
			return nil, err
		}
		data, err := reportState(ctx, s, "wheelUpgradeItem")
		if err != nil {
			return nil, err
		}
		items, ok := data["wheelUpgradeItem"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("未返回转盘数据")
		}
		remaining := reportNumber(items["174"])
		if remaining == nil || *remaining < 0 {
			return nil, fmt.Errorf("未返回有效的幸运转盘额度（174）")
		}
		limit := min(amount, int(*remaining))
		spins := 0
		warnings := []string{}
		optional := optionalGameCall(ctx, s, &warnings)
		for i := 0; i < limit; i += 5 {
			if i > 0 {
				if err := pauseAction(ctx, 300*time.Millisecond); err != nil {
					return nil, err
				}
			}
			if err := drawShare(optional); err != nil {
				return nil, err
			}
			body, err := islandCall(ctx, s, "playLuckyWheel", url.Values{"ad": {"1"}})
			if err != nil {
				return nil, fmt.Errorf("已转 %d 次：%w", spins, err)
			}
			if len(body) == 0 {
				return nil, fmt.Errorf("已转 %d 次，本次幸运转盘回执为空", spins)
			}
			spins++
		}
		return map[string]any{"spins": spins, "warnings": warnings}, nil
	}
}

// BeachStep runs only the work due now. The scheduler waits outside the queue.
type BeachResult struct {
	Skipped   string    `json:"skipped,omitempty"`
	Used      int       `json:"used"`
	NeedHelp  int       `json:"need_help"`
	Refreshed bool      `json:"refreshed"`
	Next      time.Time `json:"next"`
}

func BeachStep(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	if _, err := call(ctx, s, "startBeachActivity", nil); err != nil {
		return nil, err
	}
	data, err := s.Game.State(ctx, "beach")
	if err != nil {
		return nil, err
	}
	beach, _ := data["beach"].(map[string]any)
	rows := asList(beach["grids"])
	end := int64(numberOf(beach["endTime"]))
	if len(rows) != 5 || end <= 0 {
		return nil, fmt.Errorf("没有有效海滩数据")
	}
	own, others := 0, 0
	for _, row := range rows {
		cells := asList(row)
		if len(cells) != 5 {
			return nil, fmt.Errorf("海滩网格列数异常")
		}
		for _, cell := range cells {
			grid, ok := cell.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("海滩格子异常")
			}
			if grid["uid"] == nil {
				continue
			}
			switch idString(grid["uid"]) {
			case "", "0":
			case s.Account.ID:
				own++
			default:
				others++
			}
		}
	}
	if _, err = ClaimBeachLines(ctx, s); err != nil {
		return nil, err
	}
	res := BeachResult{NeedHelp: max(0, 5-others), Next: time.Now().Add(6 * time.Hour)}
	due := time.UnixMilli(end).Add(2 * time.Second)
	count := 0
	if own+others == 25 {
		if time.Now().Before(due) {
			res.Next = due
			return res, nil
		}
		if err = accepted(ctx, s, "refreshBeach", nil); err != nil {
			return nil, err
		}
		res.Refreshed = true
		res.NeedHelp = 5
		count = 20
	} else if others >= 5 {
		count = 25 - own - others
	}
	for i := 0; i < count; i++ {
		if err = accepted(ctx, s, "useShovel", nil); err != nil {
			return nil, fmt.Errorf("已用 %d 铲：%w", i, err)
		}
		res.Used++
		if err = pauseAction(ctx, 100*time.Millisecond); err != nil {
			return nil, err
		}
	}
	if count > 0 {
		if _, err = ClaimBeachLines(ctx, s); err != nil {
			return nil, err
		}
		if !res.Refreshed {
			res.Next = due
		}
	}
	return res, nil
}
