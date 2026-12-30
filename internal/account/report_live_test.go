package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

func TestLiveOpponentReport(t *testing.T) {
	if os.Getenv("MAOLAILE_REPORT_AUDIT") != "1" {
		t.Skip("explicit report query required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		v, e := dir.Execute(ctx, rt, c, "family-report", feature.FamilyReport)
		if e != nil {
			t.Fatal(e)
		}
		r := v.(feature.GuildReport)
		t.Log("对方公会", r.EnemyID, "名称已取得", r.EnemyName != "", "刷新时间数", len(r.FlushTimes), "未返回", r.Unavailable)
		if r.EnemyID != "" && r.EnemyName == "" {
			t.Error("缺少对方公会名称")
		}
	})
}
