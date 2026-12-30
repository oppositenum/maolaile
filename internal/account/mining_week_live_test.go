package account

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

func TestLiveMiningWeek(t *testing.T) {
	if os.Getenv("MAOLAILE_MINING_WEEK") != "1" {
		t.Skip("explicit read-only mining audit required")
	}
	withLiveMember(t, func(_ context.Context, dir *Directory, _ *runtime.AccountRuntime, c *game.Client) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		n := map[float64]int{}
		missing := 0
		for _, a := range dir.List() {
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			r, ok := dir.Get(a.ID)
			if !ok {
				t.Fatal("unknown account")
			}
			_, e := dir.Execute(ctx, r, c, "weekly-check", func(ctx context.Context, s runtime.Session) (any, error) {
				d, e := s.Game.State(ctx, "miningActivityId", "miningGroupId")
				if e != nil {
					return nil, e
				}
				activity, _ := d["miningActivityId"].(float64)
				group, _ := d["miningGroupId"].(float64)
				if group > 0 && activity > 0 {
					n[activity]++
				} else {
					missing++
				}
				return nil, nil
			})
			if e != nil {
				t.Error(e)
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Log("已分组", n, "未确认", missing)
	})
}
