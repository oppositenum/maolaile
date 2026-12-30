package feature

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// EnemyEntry contains the same public ranking fields used by the legacy view.
type EnemyEntry struct {
	UID        string `json:"uid"`
	Nickname   string `json:"nickname"`
	HeadImgURL string `json:"headimgurl"`
	PoliceName string `json:"policeName"`
}

type EnemyReport struct {
	Code int          `json:"code"`
	Data []EnemyEntry `json:"data"`
}

func rankText(raw any) string {
	text, _ := raw.(string)
	if decoded, err := url.QueryUnescape(text); err == nil {
		return decoded
	}
	return text
}

func rankAvatar(raw any) string {
	text, _ := raw.(string)
	u, err := url.Parse(text)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func rankList(ctx context.Context, s runtime.Session, cmd, key string, args url.Values) ([]any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	body, err := call(ctx, s, cmd, args)
	if err != nil {
		return nil, err
	}
	list, ok := body[key].([]any)
	if !ok || body["error"] != nil && idString(body["error"]) != "0" {
		return nil, fmt.Errorf("游戏服未返回有效的 %s 排名", cmd)
	}
	return list, nil
}

// Enemy combines weekly and overall rankings, showing occupied islands first.
// Querying a ranking must never dispatch policeEnemy or spend energy.
func Enemy(isFriend string) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if isFriend != "" && isFriend != "0" && isFriend != "1" {
			return nil, fmt.Errorf("好友筛选只支持 0 或 1")
		}
		entries := map[string]EnemyEntry{}
		empty := map[string]bool{}
		for _, weekly := range []string{"1", "0"} {
			list, err := rankList(ctx, s, "enemyRank", "enemys", url.Values{"weekly": {weekly}})
			if err != nil {
				return nil, err
			}
			for _, item := range list {
				row, _ := item.(map[string]any)
				uid := reportNumber(row["uid"])
				if uid == nil || *uid <= 0 || isFriend != "" && idString(row["isFriend"]) != isFriend {
					continue
				}
				id := strconv.FormatInt(*uid, 10)
				isEmpty := idString(row["empty"]) != "0"
				if _, seen := entries[id]; seen && !empty[id] && isEmpty {
					continue
				}
				name := rankText(row["nickname"])
				if stars := reportNumber(row["star"]); stars != nil {
					name += fmt.Sprintf("(%d🌟)", *stars)
				}
				police := rankText(row["policeName"])
				if isEmpty {
					police = "空岛"
				}
				entries[id] = EnemyEntry{UID: id, Nickname: name, HeadImgURL: rankAvatar(row["headimgurl"]), PoliceName: police}
				empty[id] = isEmpty
			}
		}
		rows := make([]EnemyEntry, 0, len(entries))
		for _, row := range entries {
			rows = append(rows, row)
		}
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i].UID, rows[j].UID
			if empty[a] != empty[b] {
				return !empty[a]
			}
			return a < b
		})
		return EnemyReport{Data: rows}, nil
	}
}

// UserInfo never serializes a complete game reply. Only named counters and
// numeric inventories are included, even when an upstream response grows.
type UserInfo struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	FamilyID      string         `json:"family_id"`
	Gold          *int64         `json:"gold"`
	Energy        *int64         `json:"energy"`
	Star          *int64         `json:"star"`
	DayDraw       *int64         `json:"day_draw"`
	WheelTimes    *int64         `json:"wheel_times"`
	BeachItems182 *int64         `json:"beach_items_182"`
	BossCannon    *int64         `json:"boss_cannon"`
	SummonStone   *int64         `json:"summon_boss_stone"`
	Details       map[string]any `json:"details,omitempty"`
}

func (info UserInfo) Legacy() map[string]any {
	out := map[string]any{"uid": info.ID, "nickname": info.Name, "familyId": info.FamilyID, "gold": info.Gold, "energy": info.Energy, "star": info.Star, "bossCannon": info.BossCannon, "summonBossStone": info.SummonStone}
	for key, v := range info.Details {
		out[key] = v
	}
	return out
}

func liveUserInfo(ctx context.Context, s runtime.Session) (UserInfo, error) {
	state, err := reportState(ctx, s, "animal", "beachItems")
	if err != nil {
		return UserInfo{}, err
	}
	if id := idString(state["uid"]); id != "" && id != s.Account.ID {
		return UserInfo{}, fmt.Errorf("返回的账号与当前账号不一致")
	}
	wheel, _ := state["wheelUpgradeItem"].(map[string]any)
	beach, _ := state["beachItems"].(map[string]any)
	info := UserInfo{
		ID: s.Account.ID, Name: s.Account.Name, FamilyID: s.Account.FamilyID,
		Gold: reportNumber(state["gold"]), Energy: reportNumber(state["energy"]), Star: reportNumber(state["star"]),
		DayDraw: reportNumber(state["elevenEnergy"]), WheelTimes: reportNumber(wheel["174"]), BeachItems182: reportNumber(beach["182"]),
		BossCannon: reportNumber(state["bossCannon"]), SummonStone: reportNumber(state["summonBossStone"]),
	}
	if n := reportNumber(state["familyId"]); n != nil {
		info.FamilyID = strconv.FormatInt(*n, 10)
	}
	if name := rankText(state["nickname"]); name != "" {
		info.Name = name
	}
	if info.DayDraw == nil {
		info.DayDraw = reportNumber(state["dayDraw"])
	}
	details := map[string]any{}
	for _, key := range []string{"createTime", "friendCount", "now", "totalGold", "dayDraw", "elevenEnergy", "dayAttack", "daySteal", "dayFriendEnergy", "clamp", "timeMachine", "monthVipEndTime", "familyCoin", "familyWeekActive", "wheelLevel", "playLuckyWheelNumDaily", "getPiecePrizeTimes"} {
		if n := reportNumber(state[key]); n != nil {
			details[key] = *n
		}
	}
	for _, key := range []string{"miningItems", "animal", "gemList", "beachItems", "wheelUpgradeItem"} {
		inventory, _ := state[key].(map[string]any)
		if inventory == nil {
			continue
		}
		selected := make(map[string]int64, len(inventory))
		for id, raw := range inventory {
			if _, err := strconv.ParseUint(id, 10, 32); err != nil {
				continue
			}
			if n := reportNumber(raw); n != nil {
				selected[id] = *n
			}
		}
		details[key] = selected
	}
	for _, key := range []string{"buildPrice", "familyDayTask"} {
		groups, _ := state[key].(map[string]any)
		if groups == nil {
			continue
		}
		selected := make(map[string]map[string]int64)
		for group, raw := range groups {
			if _, err := strconv.ParseUint(group, 10, 32); err != nil {
				continue
			}
			fields, _ := raw.(map[string]any)
			values := make(map[string]int64)
			for name, value := range fields {
				if key == "familyDayTask" {
					if name != "count" && name != "prize" {
						continue
					}
				} else if _, err := strconv.ParseUint(name, 10, 32); err != nil {
					continue
				}
				if n := reportNumber(value); n != nil {
					values[name] = *n
				}
			}
			if len(values) > 0 {
				selected[group] = values
			}
		}
		details[key] = selected
	}
	if len(details) == 0 && info.Gold == nil && info.Energy == nil && info.Star == nil && info.BossCannon == nil && info.SummonStone == nil {
		return UserInfo{}, fmt.Errorf("未取得游戏内资源数据")
	}
	info.Details = details
	return info, nil
}

func GetUserInfo(ctx context.Context, s runtime.Session) (any, error) {
	info, err := liveUserInfo(ctx, s)
	if err != nil {
		return nil, err
	}
	return info, nil
}

// UpdateUserData returns counters to the account layer. Do not overwrite
// a valid last observation with a zero inferred from a missing field.
func UpdateUserData(ctx context.Context, s runtime.Session) (any, error) {
	info, err := liveUserInfo(ctx, s)
	if err != nil {
		return nil, err
	}
	if info.BossCannon == nil && info.SummonStone == nil {
		return nil, fmt.Errorf("未返回炮弹或召唤石数量")
	}
	return info, nil
}

type FriendBossReport struct {
	UserInfo
	EligibleFriends int `json:"eligible_friends"`
	UnknownFriends  int `json:"unknown_friends"`
}

// ListFriendBossCannon reads only already available observations of other
// accounts. Looking up a friend never waits on that friend's action queue.
func ListFriendBossCannon(lookup func(string) (int64, bool)) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		info, err := liveUserInfo(ctx, s)
		if err != nil {
			return nil, err
		}
		list, err := rankList(ctx, s, "friendsRank", "friends", nil)
		if err != nil {
			return nil, err
		}
		report := FriendBossReport{UserInfo: info}
		seen := map[string]bool{s.Account.ID: true}
		for _, item := range list {
			row, _ := item.(map[string]any)
			uid := reportNumber(row["uid"])
			if uid == nil || *uid <= 0 {
				continue
			}
			id := strconv.FormatInt(*uid, 10)
			if seen[id] {
				continue
			}
			seen[id] = true
			var count int64
			var known bool
			if n := reportNumber(row["bossCannon"]); n != nil {
				count, known = *n, true
			} else if lookup != nil {
				count, known = lookup(id)
			}
			if !known {
				report.UnknownFriends++
			} else if count >= 9 {
				report.EligibleFriends++
			}
		}
		return report, nil
	}
}

// PoliceEnemy is a write action, separate from viewing enemy rankings.
// Drawing is optional and uses the same account worker and cancellation scope.
func PoliceEnemy(target string, confirmed, followDraw bool) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if !confirmed {
			return nil, fmt.Errorf("请确认对所选目标执行通缉")
		}
		if err := requireHelpTarget(s, target); err != nil {
			return nil, err
		}
		reply, err := islandCall(ctx, s, "policeEnemy", url.Values{"type": {"0"}, "targetUid": {target}})
		// The legacy service accepts 218 as an already active warrant.
		already := idString(reply["error"]) == "218"
		if err != nil && !already {
			return nil, err
		}
		result := map[string]any{"target": target, "completed": true, "already_active": already}
		if !followDraw {
			return result, nil
		}
		if err := islandPause(ctx, 2*time.Second); err != nil {
			return nil, fmt.Errorf("通缉已受理，后续转盘取消：%w", err)
		}
		// The original handler makes an initial draw followed by up to 159 more.
		value, err := Draw(160, 5, 0, "1", false)(ctx, s)
		if err != nil {
			return nil, fmt.Errorf("通缉已受理，后续转盘中止：%w", err)
		}
		draws, _ := value.(map[string]any)
		for key, v := range draws {
			result[key] = v
		}
		if draws["reason"] == "" {
			if _, err = islandCall(ctx, s, "visitIsland", url.Values{"targetUid": {target}}); err != nil {
				return nil, fmt.Errorf("通缉和转盘已完成，查看目标岛屿失败：%w", err)
			}
		}
		return result, nil
	}
}
