package account

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Read both sides of managed friendships. No energy is sent or collected.
func TestLiveFriendEnergyAudit(t *testing.T) {
	if os.Getenv("MAOLAILE_FRIEND_AUDIT") != "1" {
		t.Skip("explicit read-only check required")
	}
	withLiveMember(t, func(_ context.Context, dir *Directory, selected *runtime.AccountRuntime, c *game.Client) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		type flags struct{ send, recv int }
		all := map[string]map[string]flags{}
		for _, m := range dir.List() {
			r, ok := dir.Get(m.ID)
			if !ok {
				t.Fatal("missing member")
			}
			_, err := dir.Execute(ctx, r, c, "friends-audit", func(ctx context.Context, s runtime.Session) (any, error) {
				d, e := s.Game.Call(ctx, s.Account.ServerURL, s.Account.ZoneToken, "friendsRank", nil)
				if e != nil {
					return nil, e
				}
				rows, ok := d["friends"].([]any)
				if !ok {
					return nil, fmt.Errorf("未返回好友名单")
				}
				list := map[string]flags{}
				for _, v := range rows {
					row, _ := v.(map[string]any)
					uid, ok := row["uid"].(float64)
					if !ok {
						return nil, fmt.Errorf("好友编号缺失")
					}
					id := fmt.Sprintf("%.0f", uid)
					if id == m.ID {
						continue
					}
					a, o := row["isSend"].(float64)
					b, p := row["isRecv"].(float64)
					if !o || !p {
						return nil, fmt.Errorf("好友能量标记缺失")
					}
					list[id] = flags{int(a), int(b)}
				}
				all[m.ID] = list
				return nil, nil
			})
			if err != nil {
				t.Error(err)
			}
			time.Sleep(100 * time.Millisecond)
		}
		counts := map[string]int{}
		affected, unsent, pending := 0, 0, 0
		for id, list := range all {
			var gap, left, ready int
			for friend, f := range list {
				if f.send == 0 {
					left++
				}
				if f.recv == 1 {
					ready++
				}
				other, ok := all[friend][id]
				if !ok {
					continue
				}
				counts[fmt.Sprintf("send%d-recv%d", other.send, f.recv)]++
				if f.recv == 0 && other.send == 1 {
					gap++
				}
			}
			if gap > 0 {
				affected++
			}
			if left > 0 {
				unsent++
			}
			if ready > 0 {
				pending++
			}
			if id == selected.ID() {
				t.Log("当前账号", len(list), "未送", left, "待领", ready, "双向不一致", gap)
			}
		}
		t.Log("账号", len(all), "双向统计", counts, "收件不一致账号", affected, "未送账号", unsent, "有待领账号", pending)
	})
}
