package feature

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type food struct {
	ID, Row, FamilyID string
	RobList           map[string]bool
}

type animalBoard struct {
	foods      []food
	workerBusy bool
	ownRow     string
}

func (b animalBoard) summary() map[string]any {
	counts := make([]string, 0, len(b.foods))
	for _, item := range b.foods {
		counts = append(counts, fmt.Sprintf("%s行 %d人", item.Row, len(item.RobList)))
	}
	sort.Strings(counts)
	return map[string]any{"foods": len(b.foods), "worker_busy": b.workerBusy, "own_row": b.ownRow, "team_counts": strings.Join(counts, "、")}
}

// AnimalBoard reads the current guild lineup without collecting gold or assigning workers.
func AnimalBoard(ctx context.Context, s runtime.Session) (any, error) {
	b, err := loadAnimalBoard(ctx, s)
	if err != nil {
		return nil, err
	}
	return b.summary(), nil
}

func loadAnimalBoard(ctx context.Context, s runtime.Session) (animalBoard, error) {
	var b animalBoard
	if err := requireZone(s); err != nil {
		return b, err
	}
	body, err := call(ctx, s, "enterFamilyRob", nil)
	if err != nil {
		return b, err
	}
	if code := idString(body["error"]); code != "" && code != "0" {
		return b, fmt.Errorf("进入动物列表失败，游戏服错误码 %s", code)
	}
	rob, _ := body["familyRob"].(map[string]any)
	worker, ok := rob["worker"].(string)
	if !ok {
		return b, fmt.Errorf("动物列表缺少工人状态")
	}
	b.workerBusy = worker != ""
	items, ok := rob["foodList"].([]any)
	if !ok {
		return b, fmt.Errorf("没有动物列表")
	}
	for _, raw := range items {
		row, _ := raw.(map[string]any)
		f := food{ID: idString(row["id"]), Row: idString(row["row"]), FamilyID: idString(row["familyId"]), RobList: map[string]bool{}}
		if f.ID == "" || f.Row == "" {
			return b, fmt.Errorf("动物列表缺少编号或行号")
		}
		team, _ := row["myTeam"].(map[string]any)
		people, ok := team["robList"].([]any)
		if !ok {
			return b, fmt.Errorf("第 %s 行未返回队伍名单", f.Row)
		}
		for _, raw := range people {
			person, _ := raw.(map[string]any)
			uid := idString(person["uid"])
			if uid == "" {
				return b, fmt.Errorf("第 %s 行队伍缺少成员编号", f.Row)
			}
			f.RobList[uid] = true
		}
		if f.RobList[s.Account.ID] {
			b.ownRow = f.Row
		}
		b.foods = append(b.foods, f)
	}
	return b, nil
}

func animalFamily(ctx context.Context, s runtime.Session) (map[string]any, error) {
	body, err := call(ctx, s, "enterFamily", nil)
	if err != nil {
		return nil, err
	}
	if code := idString(body["error"]); code != "" && code != "0" {
		return nil, fmt.Errorf("进入公会失败，游戏服错误码 %s", code)
	}
	family, _ := body["family"].(map[string]any)
	if family == nil {
		return nil, fmt.Errorf("没有返回公会资料")
	}
	return family, nil
}

type AnimalMatchInfo struct {
	EnemyID string  `json:"enemy_id"`
	Score   float64 `json:"score"`
}

// AnimalMatch takes the first opponent in server order and our actual rob score.
func AnimalMatch(ctx context.Context, s runtime.Session) (any, error) {
	b, err := loadAnimalBoard(ctx, s)
	if err != nil {
		return nil, err
	}
	info := AnimalMatchInfo{}
	for _, item := range b.foods {
		if item.FamilyID != "" && item.FamilyID != "0" && item.FamilyID != s.Account.FamilyID {
			info.EnemyID = item.FamilyID
			break
		}
	}
	if info.EnemyID == "" {
		return info, nil
	}
	family, err := animalFamily(ctx, s)
	if err != nil {
		return nil, err
	}
	info.Score, err = strconv.ParseFloat(fmt.Sprint(family["robScore"]), 64)
	if err != nil || math.IsInf(info.Score, 0) || math.IsNaN(info.Score) {
		return nil, fmt.Errorf("未返回有效的公会拉取积分")
	}
	return info, nil
}

// A transport or session error is not a business rejection. Do not continue
// to another target on a response whose write outcome is uncertain.
func animalWrite(ctx context.Context, s runtime.Session, cmd string, args url.Values) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	body, err := call(ctx, s, cmd, args)
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, fmt.Errorf("游戏服响应为空，已停止")
	}
	value, failed := body["error"]
	if !failed {
		return 0, nil
	}
	code, err := strconv.Atoi(fmt.Sprint(value))
	if err != nil || code < 0 {
		return 0, fmt.Errorf("游戏服错误码无效，已停止")
	}
	if code >= 10000 {
		return 0, fmt.Errorf("游戏服错误码 %d，已停止", code)
	}
	return code, nil
}

// AnimalRoster is internal to the batch verifier. Never expose unrelated players.
type AnimalSeat struct{ Row, FoodID string }
type AnimalRoster map[string]AnimalSeat

func ReadAnimalRoster(ctx context.Context, s runtime.Session) (any, error) {
	b, err := loadAnimalBoard(ctx, s)
	if err != nil {
		return nil, err
	}
	roster := AnimalRoster{}
	for _, f := range b.foods {
		for id := range f.RobList {
			roster[id] = AnimalSeat{Row: f.Row, FoodID: f.ID}
		}
	}
	return roster, nil
}

func (b animalBoard) ownTarget() string {
	for _, f := range b.foods {
		if f.Row == b.ownRow {
			return f.ID
		}
	}
	return ""
}

// A follow wait must never hold the guild's board while a teammate joins.
func lockAnimalBoard(ctx context.Context, s runtime.Session) (func(), error) {
	if s.AnimalGate == nil {
		return func() {}, nil
	}
	select {
	case s.AnimalGate <- struct{}{}:
		return func() { <-s.AnimalGate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// An acknowledgement alone does not prove the player left. Never repeat a
// transport failure or cancel a different food that appeared during verification.
func CancelActivePull(tries int) runtime.Action {
	limit := max(1, min(tries, 3))
	return func(ctx context.Context, s runtime.Session) (any, error) {
		release, err := lockAnimalBoard(ctx, s)
		if err != nil {
			return nil, err
		}
		defer release()
		b, err := loadAnimalBoard(ctx, s)
		if err != nil {
			return nil, fmt.Errorf("取消前查询失败：%w", err)
		}
		target := b.ownTarget()
		if target == "" {
			if b.workerBusy {
				return nil, fmt.Errorf("工人忙碌但名单中未找到本人，未发起取消")
			}
			return map[string]any{"cancelled": false, "reason": "原本未拉取"}, nil
		}
		row := b.ownRow
		for i := 1; i <= limit; i++ {
			code, err := animalWrite(ctx, s, "cancelFamilyRob", nil)
			if err != nil {
				return nil, fmt.Errorf("取消结果未确认：%w", err)
			}
			for _, delay := range []time.Duration{250 * time.Millisecond, 650 * time.Millisecond} {
				if err = pauseAction(ctx, delay); err != nil {
					return nil, err
				}
				b, err = loadAnimalBoard(ctx, s)
				if err != nil {
					return nil, fmt.Errorf("取消后复查失败：%w", err)
				}
				if b.ownRow == "" && !b.workerBusy {
					return map[string]any{"cancelled": true, "row": row, "attempts": i, "reason": "已确认离队"}, nil
				}
				if b.ownRow != "" && b.ownTarget() != target {
					return nil, fmt.Errorf("当前目标已改变，仍在第 %s 行，已停止取消", b.ownRow)
				}
			}
			if b.ownRow == "" {
				return nil, fmt.Errorf("已不在队伍名单，但工人仍忙，无法确认取消")
			}
			if i == limit {
				if code != 0 {
					return nil, fmt.Errorf("游戏服拒绝取消（%d），仍在第 %s 行", code, row)
				}
				return nil, fmt.Errorf("已请求取消 %d 次，复查仍在第 %s 行", i, row)
			}
		}
		return nil, fmt.Errorf("取消未确认")
	}
}
