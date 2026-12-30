package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// GuildStatus is the single-account view used by the old family search.
type GuildStatus struct {
	Energy     int      `json:"energy"`
	Star       int      `json:"star"`
	BossCannon int      `json:"boss_cannon"`
	WheelTimes int      `json:"wheel_times"`
	FamilyID   string   `json:"family_id"`
	FlushTimes []string `json:"flush_times"`
	Animals    []string `json:"animals"`
}

// LoadGuildStatus reads energy and the animal board for this account.
func LoadGuildStatus(ctx context.Context, session runtime.Session) (any, error) {
	account := session.Account
	if account.ZoneToken == "" {
		return nil, fmt.Errorf("账号没有区服会话")
	}
	alive, err := reportState(ctx, session, "energy", "star", "bossCannon", "wheelUpgradeItem")
	if err != nil {
		return nil, err
	}
	body, err := islandCall(ctx, session, "enterFamilyRob", nil)
	if err != nil {
		return nil, err
	}
	status := GuildStatus{
		Energy:     int(numberOf(alive["energy"])),
		Star:       int(numberOf(alive["star"])),
		BossCannon: int(numberOf(alive["bossCannon"])),
		FamilyID:   account.FamilyID,
	}
	if wheel, _ := alive["wheelUpgradeItem"].(map[string]any); wheel != nil {
		status.WheelTimes = int(numberOf(wheel["174"]))
	}
	rob, ok := body["familyRob"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回公会对战信息")
	}
	for _, item := range asList(rob["myFlushTimeList"]) {
		raw := idString(item)
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue
		}
		status.FlushTimes = append(status.FlushTimes, time.UnixMilli(ms).Format("15:04"))
	}
	for _, item := range asList(rob["foodList"]) {
		row, _ := item.(map[string]any)
		if row == nil {
			continue
		}
		status.Animals = append(status.Animals, idString(row["row"])+":"+idString(row["itemId"]))

	}
	return status, nil
}

// CancelPull cancels the current animal pull for this account.
func CancelPull(ctx context.Context, session runtime.Session) (any, error) {
	return CancelActivePull(2)(ctx, session)
}

// UnlockWorkers unlocks every mine worker that is below 5.
func UnlockWorkers(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	alive, err := session.Game.State(ctx, "mineList")
	if err != nil {
		return nil, err
	}
	mines, _ := alive["mineList"].(map[string]any)
	unlocked := 0
	for id, raw := range mines {
		mine, _ := raw.(map[string]any)
		if mine == nil {
			continue
		}
		have := int(numberOf(mine["unlockNum"]))
		for have < 5 {
			if _, err := session.Game.Call(ctx, session.Account.ServerURL, session.Account.ZoneToken, "unlockWorker", url.Values{"id": {id}}); err != nil {
				return nil, err
			}
			unlocked++
			have++
		}
	}
	return map[string]any{"unlocked": unlocked}, nil
}

// ClaimGuildRewards claims boat, rob, box, and gold-chunk rewards for this account.
func ClaimGuildRewards(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	base, token := session.Account.ServerURL, session.Account.ZoneToken
	for id := 1; id <= 8; id++ {
		if _, err := session.Game.Call(ctx, base, token, "getBoatRaceScorePrize", url.Values{"id": {strconv.Itoa(id)}}); err != nil {
			return nil, err
		}
	}
	for id := 1; id <= 5; id++ {
		if _, err := session.Game.Call(ctx, base, token, "getFamilyRobScorePrize", url.Values{"id": {strconv.Itoa(id)}}); err != nil {
			return nil, err
		}
	}
	if _, err := session.Game.Call(ctx, base, token, "getFamilyBoatRacePrize", nil); err != nil {
		return nil, err
	}
	for i := 0; i < 4; i++ {
		if _, err := session.Game.Call(ctx, base, token, "openFamilyBox", nil); err != nil {
			return nil, err
		}
	}
	tasks := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress := false
		for id := 0; id <= 2; id++ {
			body, err := session.Game.Call(ctx, base, token, "getFamilyRobTaskPrize", url.Values{"id": {strconv.Itoa(id)}})
			if err != nil {
				return nil, err
			}
			if _, failed := body["error"]; !failed {
				progress = true
				tasks++
			}
		}
		if !progress {
			break
		}
	}
	chunks := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := session.Game.Call(ctx, base, token, "exchangeGoldChunk", nil)
		if err != nil {
			return nil, err
		}
		if _, failed := body["error"]; failed {
			break
		}
		chunks++
	}
	return map[string]any{"task_prizes": tasks, "gold_chunks": chunks}, nil
}

func requireZone(session runtime.Session) error {
	if session.Account.ZoneToken == "" {
		return fmt.Errorf("账号没有区服会话")
	}
	return nil
}

func asList(value any) []any {
	list, _ := value.([]any)
	return list
}
