package account

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Check the actual JSON delivered by the resource report without initiating
// an event or exchanging any inventory.
func TestLiveRotationReport(t *testing.T) {
	if os.Getenv("MAOLAILE_ROTATION_REPORT") != "1" {
		t.Skip("explicit read-only check required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		v, err := dir.Execute(ctx, rt, c, "event-status", feature.EventStatus)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(v.(map[string]any)["rotation"])
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			Current, Next string
			Evidence      []string
			Latest        int64 `json:"latest_id"`
		}
		if err = json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		t.Log(string(raw))
		if len(r.Evidence) != 4 || r.Latest <= 0 || r.Current == "" || r.Next == "" || r.Next == r.Current {
			t.Fatal("未能确认轮换顺序")
		}
		current, err := dir.Execute(ctx, rt, c, "rotation", feature.RotationStatus)
		if err != nil {
			t.Fatal(err)
		}
		if current != r.Current {
			t.Fatal("活动资源与定时检查结果不一致")
		}
	})
}
