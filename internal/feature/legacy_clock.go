package feature

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// Register without starting the mining item's four-step opening sequence.
func MondayMining(ctx context.Context, s runtime.Session) (any, error) {
	if time.Now().Weekday() != time.Monday {
		return nil, nil
	}
	_, e := islandCall(ctx, s, "miningApply", nil)
	if e != nil {
		return nil, e
	}
	_, e = islandCall(ctx, s, "getMiningRankList", url.Values{"isAllRankList": {"0"}})
	return nil, e
}

func OnlineCompanion(ctx context.Context, s runtime.Session) (any, error) {
	result, e := CheckOnline(ctx, s)
	if e != nil {
		return result, e
	}
	return result, accepted(ctx, s, "followCompanion", url.Values{"id": {"3"}})
}

type SteamState struct {
	Skipped       string
	Start         int64
	Wood, Quality int
	Added         int
}

func (r SteamState) Due() time.Time {
	return time.UnixMilli(r.Start).Add(time.Hour * time.Duration(1+2*(3-r.Wood)))
}
func (r SteamState) LogDetail() string {
	if r.Skipped != "" {
		return r.Skipped
	}
	return fmt.Sprintf("蒸箱柴火 %d/3，本轮新增 %d，预计 %s 到期", r.Wood, r.Added, r.Due().Format("15:04"))
}

func SteamStatus(ctx context.Context, s runtime.Session) (any, error) {
	d, e := islandCall(ctx, s, "enterSteamBox", url.Values{"fuid": {s.Account.ID}})
	if e != nil {
		return nil, e
	}
	box, _ := d["steamBox"].(map[string]any)
	start, wood, quality := reportNumber(box["startTime"]), reportNumber(box["firewood"]), reportNumber(box["quality"])
	if start == nil || *start < 0 || wood == nil || *wood < 0 || *wood > 3 || quality == nil {
		return nil, fmt.Errorf("蒸箱状态不完整")
	}
	return SteamState{Start: *start, Wood: int(*wood), Quality: int(*quality)}, nil
}

func SteamRound(ctx context.Context, q QueueAction, id string, owner, help bool, managed func(string) bool) (SteamState, error) {
	read := func(action runtime.Action) (SteamState, error) {
		v, e := q(ctx, id, "auto-steam", action)
		if e != nil {
			return SteamState{}, e
		}
		return v.(SteamState), nil
	}
	state, e := read(ScheduledSteamStatus)
	if e != nil {
		return state, e
	}
	if state.Skipped != "" {
		return state, nil
	}
	if !time.Now().Before(state.Due()) {
		if _, e = q(ctx, id, "open-steam", OpenSteamBox); e != nil {
			return state, e
		}
		state, e = read(SteamStatus)
		if e != nil {
			return state, e
		}
		if !time.Now().Before(state.Due()) {
			return state, fmt.Errorf("未确认蒸箱重新开始")
		}
	}
	if !help || state.Wood >= 3 {
		return state, nil
	}
	v, e := q(ctx, id, "steam-friends", func(c context.Context, s runtime.Session) (any, error) {
		return rankedPlayers(c, s, "friendsRank", "friends")
	})
	if e != nil {
		return state, e
	}
	keep := int64(50)
	if state.Quality > 1 {
		keep = 10
	}
	if owner {
		keep = 0
	}
	initial := state
	for _, uid := range v.([]string) {
		if state.Wood >= 3 || time.Now().After(state.Due()) {
			break
		}
		if uid == id || !managed(uid) {
			continue
		}
		v, e := q(ctx, uid, "steam-help", func(c context.Context, s runtime.Session) (any, error) {
			d, e := reportState(c, s, "firewood")
			if e != nil {
				return nil, e
			}
			n := reportNumber(d["firewood"])
			if n == nil || *n <= keep {
				return false, nil
			}
			data, e := call(c, s, "addFirewood", url.Values{"fuid": {id}})
			if e != nil {
				return nil, e
			}
			if code := reportNumber(data["error"]); code != nil && *code > 0 && *code < 10000 {
				return false, nil
			}
			return true, islandError("添柴", data)
		})
		if e != nil {
			return state, e
		}
		if v == true {
			after, e := read(SteamStatus)
			if e != nil {
				return state, e
			}
			if after.Start != initial.Start || after.Wood <= state.Wood {
				return state, fmt.Errorf("添柴后状态未确认，停止本轮")
			}
			state = after
		}
	}
	state.Added = state.Wood - initial.Wood
	return state, nil
}
