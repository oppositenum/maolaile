package account

import (
	"context"
	"fmt"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
	"os"
	"testing"
)

func TestLiveRoster(t *testing.T) {
	if os.Getenv("MAOLAILE_SIGN_ROSTER") != "1" {
		t.Skip("requires explicit guild query")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, c *game.Client) {
		var ids []string
		_, err := dir.Execute(ctx, rt, c, "guild-roster", func(ctx context.Context, s runtime.Session) (any, error) {
			b, e := s.Game.Call(ctx, s.Account.ServerURL, s.Account.ZoneToken, "enterFamily", nil)
			if e != nil {
				return nil, e
			}
			f, _ := b["family"].(map[string]any)
			list, _ := f["memberList"].([]any)
			t.Log("公会", f["id"], "总人数", len(list), "已签", f["signCount"])
			for _, x := range list {
				m := x.(map[string]any)
				ids = append(ids, fmt.Sprintf("%.0f", m["uid"]))
			}
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) == 0 {
			t.Fatal("未返回成员")
		}
		for _, id := range ids {
			member, ok := dir.Get(id)
			if !ok {
				t.Log("未绑定", id)
				continue
			}
			v, e := dir.Execute(ctx, member, c, "guild-sign-status", feature.GuildSignStatus)
			if e != nil {
				t.Error(id, e)
				continue
			}
			t.Log(id, v)
		}
	})
}
