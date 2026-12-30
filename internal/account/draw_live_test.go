package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Run only with the console stopped and one explicitly selected real account.
// Read-only. No reward is submitted.
func TestLiveDrawAudit(t *testing.T) {
	if os.Getenv("MAOLAILE_DRAW_AUDIT") != "1" {
		t.Skip("explicit review required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		_, err := dir.Execute(ctx, rt, c, "draw-audit", func(ctx context.Context, s runtime.Session) (any, error) {
			v, e := feature.DrawRewardAction(false)(ctx, s)
			if issue := runtime.OutcomeError(v, e); issue != nil {
				return nil, issue
			}
			report := v.(feature.DrawRewards)
			t.Log("个人已领", report.Daily.Already, "待领", report.Daily.Available, "返利", report.Rebates, "礼盒", report.Box)
			g, e := feature.ReadGuildProgress(ctx, s)
			if e != nil {
				return nil, e
			}
			t.Log("今日转盘", g.Progress, "公会任务", g.Items)
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
