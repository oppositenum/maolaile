package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Real account only. Submits the four help requests, then reads task state.
func TestLiveSignHelp(t *testing.T) {
	if os.Getenv("MAOLAILE_LIVE_SIGN_HELP") != "1" {
		t.Skip("requires explicit help collection")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		_, err := dir.Execute(ctx, rt, c, "sign-help", func(ctx context.Context, s runtime.Session) (any, error) {
			var r feature.SignReceipt
			if e := r.CollectHelp(ctx, s); e != nil {
				return nil, e
			}
			t.Log(r.Steps, r.Notes, r.Issues)
			if r.Steps != 4 {
				t.Error("incomplete help sequence")
			}
			v, e := feature.DailyProgress(ctx, s)
			if e != nil {
				return nil, e
			}
			d := v.(feature.DailyReceipt)
			g, e := feature.ReadGuildProgress(ctx, s)
			t.Log("个人已领", d.Already, "待领", d.Available, "未完成", len(d.Pending), "公会任务", g.Items)
			if e != nil {
				return nil, e
			}
			return nil, r.OutcomeError()
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
