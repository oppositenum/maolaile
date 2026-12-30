package feature

import (
	"context"
	"fmt"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// Legacy MakeActivity advances in this order every 14 days. The account
// snapshot contains historical IDs, not an authoritative event calendar.
var rotationFields = [...]string{"richmanActivityId", "beachActivityId", "riceCakeActivityId", "labaActivityId"}
var rotationNames = [...]string{"骰子活动", "海滩活动", "汤圆活动", "水果大亨"}

type rotationSnapshot struct {
	Current    string   `json:"current,omitempty"`
	Latest     int64    `json:"latest_id,omitempty"`
	Next       string   `json:"next,omitempty"`
	ServerTime string   `json:"server_time,omitempty"`
	Evidence   []string `json:"evidence"`
	Reason     string   `json:"reason,omitempty"`
}

func readRotation(data map[string]any) rotationSnapshot {
	var r rotationSnapshot
	if now := reportNumber(data["now"]); now != nil && *now >= 1e12 && *now < 1e13 {
		r.ServerTime = time.UnixMilli(*now).In(time.FixedZone("CST", 8*3600)).Format(time.DateTime)
	}
	var latest int64
	winner := -1
	for i, key := range rotationFields {
		n := reportNumber(data[key])
		if n == nil || *n < 0 {
			r.Reason = "活动编号不完整，无法判断本期活动"
			continue
		}
		r.Evidence = append(r.Evidence, fmt.Sprintf("%s %d", rotationNames[i], *n))
		if *n > latest {
			latest, winner = *n, i
		} else if *n == latest {
			winner = -1
		}
	}
	if r.Reason != "" {
		return r
	}
	if winner < 0 {
		r.Reason = "活动编号没有唯一的正数最大值，无法判断本期活动"
		return r
	}
	r.Current, r.Latest = rotationNames[winner], latest
	r.Next = rotationNames[(winner+1)%len(rotationNames)]
	return r
}

func RotationStatus(ctx context.Context, s runtime.Session) (any, error) {
	d, e := reportState(ctx, s, rotationFields[:]...)
	if e != nil {
		return nil, e
	}
	r := readRotation(d)
	if r.Reason != "" {
		return nil, fmt.Errorf("%s，暂停本轮", r.Reason)
	}
	return r.Current, nil
}

func ScheduledSteamStatus(ctx context.Context, s runtime.Session) (any, error) {
	current, e := RotationStatus(ctx, s)
	if e != nil {
		return nil, e
	}
	if current != "汤圆活动" {
		return SteamState{Skipped: fmt.Sprintf("最新活动为%v，本轮跳过开箱和添柴", current)}, nil
	}
	return SteamStatus(ctx, s)
}

func ScheduledBeach(ctx context.Context, s runtime.Session) (any, error) {
	current, e := RotationStatus(ctx, s)
	if e != nil {
		return nil, e
	}
	if current != "海滩活动" {
		return BeachResult{Skipped: fmt.Sprintf("最新活动为%v，本轮跳过海滩", current)}, nil
	}
	return BeachStep(ctx, s)
}

func (r BeachResult) LogDetail() string {
	if r.Skipped != "" {
		return r.Skipped
	}
	return fmt.Sprintf("海滩使用 %d，需助力 %d", r.Used, r.NeedHelp)
}
