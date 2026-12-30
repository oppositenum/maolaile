package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type miningResult struct {
	Opened   bool        `json:"opened"`
	Mined    bool        `json:"mined"`
	Choice   string      `json:"choice,omitempty"`
	Rounds   int         `json:"rounds"`
	Used     int         `json:"used"`
	Consumed map[int]int `json:"consumed"`
	Received mineReward  `json:"received"`
	Score    int         `json:"score"`
	Reason   string      `json:"reason,omitempty"`
}

func mineData(ctx context.Context, s runtime.Session) (map[string]any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	body, err := s.Game.State(ctx, "mine", "miningItems")
	if err != nil {
		return nil, err
	}
	if mineFailed(body) {
		return nil, fmt.Errorf("游戏服未返回有效的挖矿状态")
	}
	return body, nil
}

func mineFailed(body map[string]any) bool {
	return body == nil || (body["error"] != nil && body["error"] != float64(0))
}

func mineAmounts(v any) (mineReward, error) {
	items, ok := v.(map[string]any)
	if !ok || items == nil {
		return mineReward{}, fmt.Errorf("缺少矿石或道具数据")
	}
	var result mineReward
	for key, field := range map[string]*int{"187": &result.Score, "184": &result.Forks, "185": &result.Rockets, "186": &result.Bombs} {
		value, exists := items[key]
		if !exists {
			continue
		}
		n, ok := value.(float64)
		if !ok || n < 0 || float64(int(n)) != n {
			return mineReward{}, fmt.Errorf("矿石或道具 %s 数量无效", key)
		}
		*field = int(n)
	}
	return result, nil
}

func (r *miningResult) use(ctx context.Context, s runtime.Session, p minePlan) (mineReward, error) {
	if err := ctx.Err(); err != nil {
		return mineReward{}, err
	}
	body, err := call(ctx, s, "useMiningItem", url.Values{
		"itemId": {strconv.Itoa(p.item)}, "row": {strconv.Itoa(p.row)}, "column": {strconv.Itoa(p.column)},
	})
	if err != nil {
		return mineReward{}, err
	}
	if mineFailed(body) {
		return mineReward{}, fmt.Errorf("游戏服拒绝使用挖矿道具 %d", p.item)
	}
	reward, err := mineAmounts(body["getItem"])
	if err != nil {
		return mineReward{}, fmt.Errorf("挖矿回执异常，已停止：%w", err)
	}
	r.Used++
	r.Consumed[p.item]++
	r.Received.add(reward)
	r.Score += reward.Score
	return reward, nil
}

// OpenMining applies the four opening moves only when the mine score is zero.
func OpenMining(ctx context.Context, s runtime.Session) (any, error) {
	r := &miningResult{Consumed: make(map[int]int)}
	_, err := r.start(ctx, s)
	if err != nil {
		return nil, err
	}
	if !r.Opened {
		return map[string]any{"opened": false, "reason": "挖矿已经开启"}, nil
	}
	return map[string]any{"opened": true, "steps": r.Used, "score": r.Score}, nil
}

func (r *miningResult) start(ctx context.Context, s runtime.Session) (map[string]any, error) {
	data, err := mineData(ctx, s)
	if err != nil {
		return nil, err
	}
	items, err := mineAmounts(data["miningItems"])
	if err != nil {
		return nil, err
	}
	r.Score = items.Score
	if r.Score > 0 {
		return data, nil
	}
	reply, err := call(ctx, s, "miningApply", nil)
	if err != nil {
		return nil, err
	}
	if mineFailed(reply) {
		return nil, fmt.Errorf("申请开矿失败")
	}
	steps := [...]minePlan{
		{item: forkID, row: 4, column: 3},
		{item: bombID, row: 4, column: 3},
		{item: bombID, row: 5, column: 2},
		{item: rocketID, row: 6, column: 3},
	}
	for i, p := range steps {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
		if _, err := r.use(ctx, s, p); err != nil {
			return nil, fmt.Errorf("开矿第 %d 步失败：%w", i+1, err)
		}
	}
	data, err = mineData(ctx, s)
	if err != nil {
		return nil, err
	}
	items, err = mineAmounts(data["miningItems"])
	if err != nil {
		return nil, err
	}
	if items.Score != 50 {
		return nil, fmt.Errorf("开矿后积分为 %d，预期 50，请手动检查", items.Score)
	}
	r.Opened = true
	r.Score = items.Score
	return data, nil
}

func (r *miningResult) round(ctx context.Context, s runtime.Session, data map[string]any) error {
	board, err := readBoard(data)
	if err != nil {
		return err
	}
	p := board.choose()
	if p.item == 0 {
		r.Reason = "没有可挖位置，请手动挖到倒数第二层"
		return nil
	}
	r.Choice = fmt.Sprintf("%d-%d-%d", p.item, p.column, p.row)
	var got mineReward
	for i := 0; i < p.hits; i++ {
		reward, err := r.use(ctx, s, p)
		if err != nil {
			return err
		}
		got.add(reward)
		if got == p.reward {
			break
		}
	}
	r.Mined = true
	r.Rounds++
	return nil
}

// MineOnce makes one selection without applying for or opening a mine.
func MineOnce(ctx context.Context, s runtime.Session) (any, error) {
	data, err := mineData(ctx, s)
	if err != nil {
		return nil, err
	}
	r := &miningResult{Consumed: make(map[int]int)}
	if err := r.round(ctx, s, data); err != nil {
		return nil, err
	}
	return map[string]any{"mined": r.Mined, "choice": r.Choice, "used": r.Used, "score": r.Received.Score, "received": r.Received, "reason": r.Reason}, nil
}

// Mine follows the legacy quantity mode when quantity is set. Otherwise it
// stops at the target score, defaulting to one selection with no target.
func Mine(quantity, targetScore int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if quantity < 0 || targetScore < 0 {
			return nil, fmt.Errorf("挖矿次数和目标积分不能为负数")
		}
		r := &miningResult{Consumed: make(map[int]int)}
		data, err := r.start(ctx, s)
		if err != nil {
			return nil, err
		}
		if targetScore > 0 && r.Score >= targetScore {
			r.Reason = "已达到目标分数"
			return r, nil
		}
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := r.round(ctx, s, data); err != nil {
				return nil, fmt.Errorf("已完成 %d 轮，使用 %d 件道具：%w", r.Rounds, r.Used, err)
			}
			if r.Reason != "" {
				return r, nil
			}
			if quantity > 0 && r.Rounds >= quantity || quantity == 0 && r.Score >= targetScore {
				return r, nil
			}
			data, err = mineData(ctx, s)
			if err != nil {
				return nil, err
			}
		}
	}
}

// ContinueMining reports whether another scheduled turn is possible.
func (r *miningResult) ContinueMining() bool { return r.Mined && r.Reason == "" }
