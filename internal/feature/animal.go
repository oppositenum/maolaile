package feature

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// PullAnimals follows the server list order. Accounts with follow rules
// refresh guild membership and wait before each of the legacy 21 rounds.
// Only the last round permits a row match without a teammate.
func PullAnimals(ctx context.Context, s runtime.Session) (any, error) {
	return pullAnimals(ctx, s, "")
}

// PullWithLeader is only used for an explicitly selected guild batch.
// Keep the stored rule intact. Never use an unoccupied row as a fallback.
func PullWithLeader(leader string) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		return pullAnimals(ctx, s, leader)
	}
}

func pullAnimals(ctx context.Context, s runtime.Session, leader string) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	rows := NormalizePullRows(s.Account.PullRows)
	if rows == "" || rows == "0" {
		return map[string]any{"pulled": false, "reason": "拉取规则为空"}, nil
	}
	if _, err := s.Game.Alive(ctx, s.Account.ServerURL, s.Account.ZoneToken); err != nil {
		return nil, fmt.Errorf("拉取前检查：%w", err)
	}
	if _, err := call(ctx, s, "collectMineGold", nil); err != nil {
		return nil, err
	}

	follow := strings.TrimSpace(s.Account.FollowUIDs)
	rounds := 1
	if follow != "" {
		rounds = 21
	}
	var tried, rejected []string
	var result map[string]any
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	for round := 1; round <= rounds; round++ {
		if release != nil {
			release()
			release = nil
		}
		var wanted map[string]bool
		if follow != "" {
			family, err := animalFamily(ctx, s)
			if err != nil {
				return nil, err
			}
			wanted = map[string]bool{}
			for _, uid := range strings.Split(follow, ",") {
				wanted[strings.TrimSpace(uid)] = true
			}
			for _, raw := range asList(family["memberList"]) {
				member, _ := raw.(map[string]any)
				wanted[idString(member["uid"])] = true
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(5 * time.Second):
			}
		}
		var err error
		release, err = lockAnimalBoard(ctx, s)
		if err != nil {
			return nil, err
		}
		board, err := loadAnimalBoard(ctx, s)
		if err != nil {
			return nil, err
		}
		result = board.summary()
		result["rounds"] = round
		result["pulled"] = false
		if board.workerBusy || board.ownRow != "" {
			result["reason"] = "工人忙碌"
			continue
		}
		seen := map[string]bool{}
		choices := []food{}
		var backup *food
		allowFill := leader != "" && s.Account.ID != leader && follow == ""
		var full []string
		for _, item := range board.foods {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			match := round == rounds && rowAllowed(rows, item.Row)
			for uid := range item.RobList {
				if wanted[uid] {
					match = true
					break
				}
			}
			if match {
				if len(item.RobList) >= 4 {
					full = append(full, item.Row)
					continue
				}
				choices = append(choices, item)
			} else if allowFill && item.RobList[leader] && len(item.RobList) < 4 {
				backup = &item
			}
		}
		if len(full) > 0 {
			result["full_rows"] = strings.Join(full, ",")
		}
		if backup != nil {
			choices = append(choices, *backup)
		}
		onlyCapacity := true
		for _, item := range choices {
			fill := backup != nil && item.ID == backup.ID
			if fill {
				if !onlyCapacity {
					break
				}
				// Recheck both membership and capacity after earlier workers completed.
				fresh, err := loadAnimalBoard(ctx, s)
				if err != nil {
					return result, err
				}
				result["team_counts"] = fresh.summary()["team_counts"]
				if fresh.workerBusy || fresh.ownRow != "" {
					result["reason"] = "工人忙碌"
					break
				}
				open := false
				for _, candidate := range fresh.foods {
					if candidate.ID == item.ID && candidate.RobList[leader] && len(candidate.RobList) < 4 {
						open = true
						break
					}
				}
				if !open {
					result["reason"] = "主账号队伍已满或目标已变更"
					break
				}
			}

			tried = append(tried, item.Row)
			code, err := animalWrite(ctx, s, "robFamilyFood", url.Values{"foodId": {item.ID}})
			if err != nil {
				addAttempts(result, tried, rejected)
				return result, fmt.Errorf("第 %s 行拉取停止：%w", item.Row, err)
			}
			if code != 0 {
				if code != 418 {
					onlyCapacity = false
				}
				rejected = append(rejected, fmt.Sprintf("%s行(%d)", item.Row, code))
				continue
			}
			result["row"] = item.Row
			result["food_id"] = item.ID
			addAttempts(result, tried, rejected)
			// Only re-read after acknowledgement. A missing seat never authorizes
			// another write, even if the roster has not caught up yet.
			for _, delay := range []time.Duration{250 * time.Millisecond, 600 * time.Millisecond, 1100 * time.Millisecond} {
				if err = pauseAction(ctx, delay); err != nil {
					return result, err
				}
				current, e := loadAnimalBoard(ctx, s)
				if e != nil {
					err = e
					continue
				}
				err = nil
				for k, v := range current.summary() {
					result[k] = v
				}
				if current.ownRow == item.Row && current.ownTarget() == item.ID {
					result["pulled"] = true
					if fill {
						result["filled"] = true
						result["reason"] = "补入主账号队伍"
					}
					return result, nil
				}
			}
			if err != nil {
				return result, fmt.Errorf("提交后未能确认入队：%w", err)
			}
			return result, fmt.Errorf("游戏服已受理，复查未在第 %s 行目标队伍中找到本人", item.Row)
		}
		if round == rounds && onlyCapacity && (len(full) > 0 || len(rejected) > 0) && result["reason"] == nil {
			if len(rejected) > 0 {
				result["reason"] = "可选队伍拒绝加入（418），无其他补位目标"
			} else {
				result["reason"] = "规则内队伍均已有 4 人，无其他补位目标"
			}
		}
	}
	addAttempts(result, tried, rejected)
	if result["reason"] != nil {
		return result, nil
	}
	if len(rejected) > 0 {
		return result, fmt.Errorf("拉取被拒绝 %d 次，行号和游戏服错误码 %s", len(rejected), strings.Join(rejected[max(0, len(rejected)-6):], "、"))
	}
	result["reason"] = "没有符合规则的动物"
	return result, nil
}

func addAttempts(result map[string]any, tried, rejected []string) {
	result["attempts"] = len(tried)
	result["tried_rows"] = strings.Join(tried, ",")
	result["rejected_rows"] = strings.Join(rejected, "、")
}

func rowAllowed(rows, row string) bool {
	for _, part := range strings.Split(NormalizePullRows(rows), ",") {
		if strings.TrimSpace(part) == row {
			return true
		}
	}
	return false
}

func idString(value any) string {
	switch n := value.(type) {
	case nil:
		return ""
	case float64:
		return fmt.Sprintf("%.0f", n)
	case string:
		return n
	default:
		return fmt.Sprint(n)
	}
}

// NormalizePullRows maps the old "-1" input to a disabled rule.
func NormalizePullRows(input string) string {
	input = strings.TrimSpace(input)
	if len(input) > 1 && strings.Trim(input, "123456") == "" {
		return strings.Join(strings.Split(input, ""), ",")
	}
	if input == "-1" {
		return "0"
	}
	return input
}
