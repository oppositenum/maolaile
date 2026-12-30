package account

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

func TestLiveDrawProgress(t *testing.T) {
	path := os.Getenv("MAOLAILE_DRAW_PLAN")
	if path == "" {
		t.Skip("explicit read-only plan required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		var jobs map[string]map[string]bool
		if e = json.Unmarshal(raw, &jobs); e != nil {
			t.Fatal(e)
		}
		for id, j := range jobs {
			if !j["auto-draw"] {
				continue
			}
			r, ok := dir.Get(id)
			if !ok {
				t.Fatal("unknown member")
			}
			_, e = dir.Execute(ctx, r, c, "draw-progress", func(ctx context.Context, s runtime.Session) (any, error) {
				d, e := s.Game.State(ctx, "dayDraw", "energy")
				if e == nil {
					if d["dayDraw"] == nil || d["energy"] == nil {
						t.Error("缺少进度或能量")
					}
					t.Log("progress", s.Account.FamilyID, d["dayDraw"], d["energy"])
				}
				return nil, e
			})
			if e != nil {
				t.Error(e)
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}
