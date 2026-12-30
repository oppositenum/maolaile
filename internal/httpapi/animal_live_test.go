package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

// Maintenance only. No schedules are restored. Require explicitly selected
// real members, a specific active food and a board with no other openings.
func TestLiveGuildFill(t *testing.T) {
	owner, target, selected := os.Getenv("MAOLAILE_LIVE_OWNER"), os.Getenv("MAOLAILE_FILL_TARGET"), os.Getenv("MAOLAILE_FILL_MEMBERS")
	if owner == "" || target == "" || selected == "" {
		t.Skip("requires explicit owner, members and active food")
	}
	ids := strings.Split(selected, ",")
	if len(ids) > 3 || len(uidSet(selected)) != len(ids) {
		t.Fatal("select 1–3 distinct members")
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
	dir := account.NewDirectory(scoped)
	defer dir.Close()
	if err = dir.Load(ctx); err != nil {
		t.Fatal(err)
	}
	lead, ok := dir.Get(owner)
	if !ok {
		t.Fatal("missing owner")
	}
	s := newServer(dir, nil)
	var members []runtime.Snapshot
	for _, id := range ids {
		rt, ok := dir.Get(id)
		if !ok || id == owner {
			t.Fatal("invalid selection")
		}
		a := rt.Snapshot()
		if a.FamilyID != lead.Snapshot().FamilyID || a.FollowUIDs != "" || a.PullRows == "0" || a.PullRows == "" {
			t.Fatal("rule or guild changed")
		}
		members = append(members, a)
	}
	board := s.animalStep(ctx, members[0], "verify-animals", feature.ReadAnimalRoster)
	if board.Error != "" {
		t.Fatal(board.Error)
	}
	roster := board.Result.(feature.AnimalRoster)
	if roster[owner].FoodID != target {
		t.Fatal("target changed")
	}
	seats := map[string]int{}
	for _, v := range roster {
		seats[v.FoodID]++
	}
	if seats[target]+len(ids) > 4 {
		t.Fatal("insufficient seats")
	}
	for _, a := range members {
		if roster[a.ID].Row != "" {
			t.Fatal("member already active")
		}
	}
	for food, n := range seats {
		if food != target && n < 4 {
			t.Fatal("other openings")
		}
	}
	status := s.animalStep(ctx, members[0], "animal-board", feature.AnimalBoard)
	if status.Error != "" || status.Result.(map[string]any)["foods"] != len(seats) {
		t.Fatal("board changed or empty rows")
	}
	// Exercise the same default mode as a guild batch from the older page.
	results, fill, err := s.manualGuildPull(ctx, members, lead.Snapshot().FamilyID, "")
	if err != nil || !fill {
		t.Fatalf("default guild fill not enabled: %v", err)
	}
	for i, row := range results {
		if row.Error != "" {
			t.Fatal(row.Error)
		}
		r := row.Result.(map[string]any)
		t.Log("member", i+1, "confirmed", r["pulled"], "row", r["own_row"], "board", r["team_counts"])
		if r["final_checked"] != true || r["filled"] != true || r["pulled"] != true || r["food_id"] != target {
			t.Fatal("unconfirmed placement")
		}
	}
}
