package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// This opt-in test can claim one real gift. Only repeat after verified success.
func TestLiveReturnGift(t *testing.T) {
	if os.Getenv("MAOLAILE_CLAIM_RETURN_GIFT") != "1" {
		t.Skip("requires explicit permission to claim a return gift")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		claim := func() string {
			v, err := dir.Execute(ctx, rt, c, "claim-return-gift", feature.ClaimReturnGift)
			if err != nil {
				t.Fatal(err)
			}
			return v.(feature.ReturnGiftResult).Status
		}
		switch first := claim(); first {
		case "本次新领", "此前已领":
			if next := claim(); next != "此前已领" {
				t.Fatalf("重复检查返回 %s", next)
			}
		case "无回归资格":
			t.Log(first)
		default:
			t.Fatalf("未知领取状态 %s", first)
		}
	})
}
