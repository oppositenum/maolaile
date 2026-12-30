package account

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Audit current game flags only. Do not submit attendance or claim rewards.
func TestLiveAttendanceAudit(t *testing.T) {
	if os.Getenv("MAOLAILE_ATTENDANCE_AUDIT") != "1" {
		t.Skip("explicit read-only audit required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		counts := map[string]int{}
		for _, m := range dir.List() {
			r, ok := dir.Get(m.ID)
			if !ok {
				t.Fatal("unknown member")
			}
			_, e := dir.Execute(ctx, r, c, "attendance-audit", func(ctx context.Context, s runtime.Session) (any, error) {
				d, e := s.Game.State(ctx, "isFamilySign", "isSignToday", "familySignPrizeFlag")
				if e != nil {
					return nil, e
				}
				counts[m.FamilyID]++
				if d["isFamilySign"] != float64(1) || d["isSignToday"] != float64(1) || d["familySignPrizeFlag"] != float64(7) {
					v, err := feature.GuildSignStatus(ctx, s)
					status, _ := v.(map[string]any)
					t.Log("check", m.FamilyID, "guild", d["isFamilySign"], "personal", d["isSignToday"], "tiers", d["familySignPrizeFlag"], "signed", status["sign_count"], "members", status["members"], err)
				}
				return nil, nil
			})
			if e != nil {
				t.Error(e)
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Log("checked", counts)
	})
}
