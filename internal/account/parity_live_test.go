package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Only directory reads and real game queries. Never accept friends or move inventory.
func TestLiveParityReads(t *testing.T) {
	if os.Getenv("MAOLAILE_PARITY_READ") != "1" {
		t.Skip("requires explicit read-only check")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		steps := []struct {
			name, key string
			action    runtime.Action
		}{
			{"friend-requests", "application_count", feature.FriendRequests},
			{"piece-requests", "donation_count", feature.DonationList},
			{"piece-status", "remaining", feature.DoneUserPiece},
			{"pet-status", "count", func(ctx context.Context, s runtime.Session) (any, error) {
				d, e := s.Game.State(ctx, "companionList")
				if e != nil {
					return nil, e
				}
				pets, ok := d["companionList"].(map[string]any)
				if !ok {
					t.Error("宠物列表未返回")
				}
				return map[string]any{"count": len(pets)}, nil
			}},
		}
		for _, step := range steps {
			v, e := dir.Execute(ctx, rt, c, step.name, step.action)
			if e != nil {
				t.Error(step.name, e)
				continue
			}
			t.Log(step.name, step.key, v.(map[string]any)[step.key])
		}
	})
}

// Read the current steam box without opening it or donating firewood.
func TestLiveSteamStatus(t *testing.T) {
	if os.Getenv("MAOLAILE_STEAM_STATUS") != "1" {
		t.Skip("requires explicit read-only check")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		v, e := dir.Execute(ctx, rt, c, "steam-status", feature.SteamStatus)
		if e != nil {
			t.Fatal(e)
		}
		t.Log(v.(feature.SteamState).LogDetail())
	})
}

// Read the rotation guard only. Never open the box or start a beach round.
func TestLiveSteamRotation(t *testing.T) {
	if os.Getenv("MAOLAILE_STEAM_STATUS") != "1" {
		t.Skip("requires explicit read-only check")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		current, e := dir.Execute(ctx, rt, c, "rotation", feature.RotationStatus)
		if e != nil {
			t.Fatal(e)
		}
		v, e := dir.Execute(ctx, rt, c, "steam-check", feature.ScheduledSteamStatus)
		if e != nil {
			t.Fatal(e)
		}
		box := v.(feature.SteamState)
		if (current == "汤圆活动") != (box.Skipped == "") {
			t.Fatal("蒸箱计划与最新活动不一致")
		}
		t.Log(box.LogDetail())
	})
}
