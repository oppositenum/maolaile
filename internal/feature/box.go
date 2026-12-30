package feature

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// BetweenFish is the gap between box catches. Tests set it to zero.
var BetweenFish = 500 * time.Millisecond

const (
	BoxKeep  = "keep"
	BoxOnce  = "once"
	BoxOther = "other"
)

var gemIDs = map[string]string{
	"25": "黄水晶",
	"26": "紫水晶",
	"27": "黑水晶",
	"28": "绿宝石",
	"29": "红宝石",
	"30": "钻石",
}

// CatchBoxes fishes one account's own boxes or other players' boxes.
// mode is keep, once, or other. quality 0 accepts every box.
func CatchBoxes(ctx context.Context, session runtime.Session, mode string, quality, amount int) (any, error) {
	if session.Account.ZoneToken == "" {
		return nil, fmt.Errorf("账号没有区服会话")
	}
	if amount <= 0 {
		return nil, fmt.Errorf("目标数量要大于 0")
	}
	switch mode {
	case BoxKeep:
		return fishOwn(ctx, session, quality, amount, true)
	case BoxOnce:
		return fishOwn(ctx, session, quality, amount, false)
	case BoxOther:
		return fishOthers(ctx, session, quality, amount)
	default:
		return nil, fmt.Errorf("未知抓取方式")
	}
}

// RefreshBoxes enters the gold mine with flush type 1, matching the old refresh button.
func RefreshBoxes(ctx context.Context, session runtime.Session) (any, error) {
	if session.Account.ZoneToken == "" {
		return nil, fmt.Errorf("账号没有区服会话")
	}
	quality, ids, err := enterMine(ctx, session, session.Account.ID, "1")
	if err != nil {
		return nil, err
	}
	return map[string]any{"refreshed": true, "quality": quality, "boxes": ids}, nil
}

type fishResult struct {
	Hits    int      `json:"hits"`
	Tries   int      `json:"tries"`
	Quality int      `json:"quality"`
	Boxes   []string `json:"boxes"`
}

func fishOwn(ctx context.Context, session runtime.Session, quality, amount int, keep bool) (any, error) {
	boxQuality, ids, err := enterMine(ctx, session, session.Account.ID, "0")
	if err != nil {
		return nil, err
	}
	result := fishResult{Quality: boxQuality, Boxes: ids}
	if quality != 0 && boxQuality != quality {
		return result, nil
	}
	if err := fishIDs(ctx, session, session.Account.ID, boxQuality, ids, amount, true, &result); err != nil {
		return nil, err
	}
	if !keep || result.Hits >= amount {
		return result, nil
	}
	for result.Hits < amount {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		boxQuality, ids, err = enterMine(ctx, session, session.Account.ID, "1")
		if err != nil {
			return nil, err
		}
		result.Quality = boxQuality
		result.Boxes = ids
		if quality != 0 && boxQuality != quality {
			continue
		}
		if len(ids) == 0 {
			return result, nil
		}
		if err := fishIDs(ctx, session, session.Account.ID, boxQuality, ids, amount, true, &result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func fishOthers(ctx context.Context, session runtime.Session, quality, amount int) (any, error) {
	body, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "getGoldMineHelpList", nil)
	if err != nil {
		return nil, err
	}
	rawList, _ := body["helpList"].([]any)
	result := fishResult{}
	for _, item := range rawList {
		if result.Hits >= amount {
			break
		}
		row, _ := item.(map[string]any)
		if row == nil {
			continue
		}
		rowQuality := int(numberOf(row["quality"]))
		if quality != 0 && rowQuality != quality {
			continue
		}
		uid := idString(row["uid"])
		_, ids, err := enterMine(ctx, session, uid, "0")
		if err != nil {
			return nil, err
		}
		if err := fishIDs(ctx, session, uid, rowQuality, ids, amount, false, &result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func fishIDs(ctx context.Context, session runtime.Session, uid string, boxQuality int, ids []string, amount int, limit bool, result *fishResult) error {
	count := 0
	for _, id := range ids {
		if result.Hits >= amount {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if BetweenFish > 0 {
			timer := time.NewTimer(BetweenFish)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		hit, tried, err := fishOne(ctx, session, uid, id)
		if err != nil {
			return err
		}
		if tried {
			result.Tries++
		}
		count++
		if hit {
			result.Hits++
			if !limit {
				return nil
			}
			if (boxQuality == 1 || boxQuality == 2) && count == 2 {
				return nil
			}
			if boxQuality == 3 {
				return nil
			}
		}
	}
	return nil
}

func enterMine(ctx context.Context, session runtime.Session, fuid, flushType string) (int, []string, error) {
	body, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "enterGoldMine", url.Values{
		"fuid": {fuid},
		"type": {flushType},
	})
	if err != nil {
		return 0, nil, err
	}
	mine, _ := body["goldMine"].(map[string]any)
	if mine == nil {
		return 0, nil, fmt.Errorf("没有宝箱数据")
	}
	list, _ := mine["treasureList"].(map[string]any)
	var ids []string
	for _, id := range []string{"21", "22", "23"} {
		if _, ok := list[id]; ok {
			ids = append(ids, id)
		}
	}
	return int(numberOf(mine["quality"])), ids, nil
}

func fishOne(ctx context.Context, session runtime.Session, fuid, id string) (hit bool, tried bool, err error) {
	body, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "goldMineFish", url.Values{
		"fuid": {fuid},
		"id":   {id},
	})
	if err != nil {
		return false, false, err
	}
	item, ok := body["getItem"].(map[string]any)
	if !ok {
		return false, false, nil
	}
	for gemID := range gemIDs {
		if _, found := item[gemID]; found {
			return true, true, nil
		}
	}
	return false, true, nil
}

func numberOf(value any) float64 {
	n, _ := value.(float64)
	return n
}
