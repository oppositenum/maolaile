package account

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

// Run only during maintenance with the console stopped. This uses the real
// online query and never fabricates or invalidates the account session.
func withLiveMember(t *testing.T, run func(context.Context, *Directory, *runtime.AccountRuntime, *game.Client)) {
	t.Helper()
	owner, id := os.Getenv("MAOLAILE_LIVE_OWNER"), os.Getenv("MAOLAILE_LIVE_MEMBER")
	if owner == "" || id == "" {
		t.Skip("requires one explicitly selected real account")
	}
	cfg, err := config.Load("../../config.json")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scoped := store.NewAccountStore(db).ForOwner(owner)
	key := cfg.KeyFile
	if !filepath.IsAbs(key) {
		key = filepath.Join("../..", key)
	}
	if err = scoped.UseKey(key); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dir := NewDirectory(scoped)
	defer dir.Close()
	if err = dir.Load(ctx); err != nil {
		t.Fatal(err)
	}
	rt, ok := dir.Get(id)
	if !ok {
		t.Fatal("account not in owner directory")
	}
	run(ctx, dir, rt, game.NewClient())
}
func TestLiveOnlineRecovery(t *testing.T) {
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		for i := 1; i <= 2; i++ {
			value, err := dir.Execute(ctx, rt, client, "check-online", feature.CheckOnline)
			attempts := 0
			for _, row := range rt.Logs() {
				if row.Action == "auto-reconnect" {
					attempts++
					t.Log("reconnect success", row.OK)
				}
			}
			t.Logf("online query %d, total automatic reconnects %d", i, attempts)
			if err != nil {
				t.Fatal(err)
			}
			if attempts > 1 || value.(map[string]any)["online"] != true {
				t.Fatal("online check failed or repeated reconnect")
			}
		}
	})
}
func TestLiveAnimalBoard(t *testing.T) {
	if os.Getenv("MAOLAILE_BOARD") != "1" {
		t.Skip("explicit board query required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		_, err := rt.DoNamed(ctx, nil, "animal-board", func(ctx context.Context, s runtime.Session) (any, error) {
			// Read only. Do not renew, save, or change any game state.
			b, e := client.Call(ctx, s.Account.ServerURL, s.Account.ZoneToken, "enterFamilyRob", nil)
			if e != nil {
				return nil, e
			}
			board, _ := b["familyRob"].(map[string]any)
			rows, _ := board["foodList"].([]any)
			if len(rows) == 0 {
				return nil, errors.New("missing board")
			}
			members := map[string]bool{}
			for _, acct := range dir.List() {
				if acct.FamilyID == s.Account.FamilyID {
					members[acct.ID] = true
				}
			}
			t.Log("members", len(members), "busy", board["worker"] != "")
			for _, v := range rows {
				row := v.(map[string]any)
				team, _ := row["myTeam"].(map[string]any)
				people, _ := team["robList"].([]any)
				for _, person := range people {
					data, _ := person.(map[string]any)
					id := fmt.Sprint(data["uid"])
					if n, ok := data["uid"].(float64); ok {
						id = fmt.Sprintf("%.0f", n)
					}
					if members[id] && len(id) >= 3 {
						t.Log("row", row["row"], "member suffix", id[len(id)-3:])
					}
					delete(members, id)
				}
				t.Log("row", row["row"], "team", len(people))
			}
			t.Log("not on board", len(members))
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestLiveSinglePull(t *testing.T) {
	if os.Getenv("MAOLAILE_SINGLE_PULL") != "1" {
		t.Skip("requires explicit permission for a single pull")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		v, err := dir.Execute(ctx, rt, client, "pull-animals", feature.PullAnimals)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(v)
	})
}

// Explicit maintenance query using the production worker and board parser.
func TestLiveAnimalDetails(t *testing.T) {
	if os.Getenv("MAOLAILE_BOARD") != "1" {
		t.Skip("explicit board query required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		board, err := dir.Execute(ctx, rt, client, "animal-board", feature.AnimalBoard)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(board)
		match, err := dir.Execute(ctx, rt, client, "animal-match", feature.AnimalMatch)
		if err != nil {
			t.Fatal(err)
		}
		info := match.(feature.AnimalMatchInfo)
		t.Log("opponent available", info.EnemyID != "", "score", info.Score)
	})
}

// Opt in per member. Require the operator's exact live target and current
// lineup before allowing a single real guild fallback.
func TestLiveLeaderFill(t *testing.T) {
	target := os.Getenv("MAOLAILE_FILL_TARGET")
	if target == "" {
		t.Skip("requires a real food ID")
	}
	owner := os.Getenv("MAOLAILE_LIVE_OWNER")
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		leader, ok := dir.Get(owner)
		if !ok || leader.Snapshot().FamilyID != rt.Snapshot().FamilyID || owner == rt.ID() {
			t.Fatal("invalid guild")
		}
		value, err := dir.Execute(ctx, rt, client, "pull-animals", func(ctx context.Context, s runtime.Session) (any, error) {
			data, e := s.Game.Call(ctx, s.Account.ServerURL, s.Account.ZoneToken, "enterFamilyRob", nil)
			if e != nil {
				return nil, e
			}
			board, _ := data["familyRob"].(map[string]any)
			rows, _ := board["foodList"].([]any)
			if board["worker"] != "" || len(rows) == 0 || s.Account.FollowUIDs != "" {
				return nil, errors.New("board or worker changed")
			}
			found := false
			for _, v := range rows {
				row := v.(map[string]any)
				team, _ := row["myTeam"].(map[string]any)
				people, _ := team["robList"].([]any)
				if row["id"] != target {
					if len(people) < 4 {
						return nil, errors.New("other openings, stop")
					}
					continue
				}
				if len(people) >= 4 {
					return nil, errors.New("target already full")
				}
				for _, p := range people {
					uid := p.(map[string]any)["uid"]
					id := fmt.Sprint(uid)
					if n, ok := uid.(float64); ok {
						id = fmt.Sprintf("%.0f", n)
					}
					if id == owner {
						found = true
					}
				}
			}
			if !found {
				return nil, errors.New("leader or food changed")
			}
			return feature.PullWithLeader(owner)(ctx, s)
		})
		if err != nil {
			t.Fatal(err)
		}
		m := value.(map[string]any)
		t.Log(m["team_counts"], "confirmed row", m["own_row"])
		if m["filled"] != true || m["food_id"] != target || m["own_row"] != m["row"] {
			t.Fatal("fill not confirmed")
		}
	})
}

// A maintenance run may only cancel the selected member's specified live food.
func TestLiveCancelTarget(t *testing.T) {
	target := os.Getenv("MAOLAILE_CANCEL_TARGET")
	if target == "" {
		t.Skip("requires a specific live food")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		v, err := dir.Execute(ctx, rt, client, "cancel-pull", func(ctx context.Context, s runtime.Session) (any, error) {
			b, e := s.Game.Call(ctx, s.Account.ServerURL, s.Account.ZoneToken, "enterFamilyRob", nil)
			if e != nil {
				return nil, e
			}
			board, _ := b["familyRob"].(map[string]any)
			rows, _ := board["foodList"].([]any)
			for _, raw := range rows {
				row, _ := raw.(map[string]any)
				if row["id"] != target {
					continue
				}
				team, _ := row["myTeam"].(map[string]any)
				people, _ := team["robList"].([]any)
				for _, v := range people {
					p, _ := v.(map[string]any)
					id := fmt.Sprint(p["uid"])
					if n, ok := p["uid"].(float64); ok {
						id = fmt.Sprintf("%.0f", n)
					}
					if id == rt.ID() {
						return feature.CancelPull(ctx, s)
					}
				}
			}
			return nil, errors.New("specified target no longer active")
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Log(v)
		if v.(map[string]any)["cancelled"] != true {
			t.Fatal("not verified")
		}
	})
}
