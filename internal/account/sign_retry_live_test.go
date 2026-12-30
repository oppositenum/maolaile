package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Explicitly opt in to completing missing sign-ins and milestones for one account.
func TestLiveRetrySign(t *testing.T) {
	if os.Getenv("MAOLAILE_SIGN_RETRY") != "1" {
		t.Skip("requires explicit sign repair")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		for range 2 {
			v, e := dir.Execute(ctx, rt, c, "auto-sign", feature.RetrySign)
			if err := runtime.OutcomeError(v, e); err != nil {
				t.Fatal(err)
			}
			r := v.(feature.SignCheck)
			t.Log(r.LogDetail(), "补交次数", r.Submitted)
			if r.Submitted > 0 && os.Getenv("MAOLAILE_SIGN_EXPECT_COMPLETE") == "1" {
				t.Fatal("unexpected submission")
			}
		}
	})
}
