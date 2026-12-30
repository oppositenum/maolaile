package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/store"
)

// Maintenance only. Real owner and incoming energy only, no outgoing gifts.
// Use an independent plan file so this cannot reconfigure production jobs.
func TestLiveGuildEnergy(t *testing.T) {
	owner := os.Getenv("MAOLAILE_LIVE_OWNER")
	if owner == "" || os.Getenv("MAOLAILE_COLLECT_FRIEND_ENERGY") != "1" {
		t.Skip("requires one explicitly selected owner")
	}
	if untilNext(time.Now(), dailySlots["guild-daily"]) < 5*time.Minute {
		t.Skip("too close to a scheduled run")
	}
	cfg, e := config.Load("../../config.json")
	if e != nil {
		t.Fatal(e)
	}
	db, e := store.Open(cfg.MySQLDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	scoped := store.NewAccountStore(db).ForOwner(owner)
	key := cfg.KeyFile
	if !filepath.IsAbs(key) {
		key = filepath.Join("../..", key)
	}
	if e = scoped.UseKey(key); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dir := account.NewDirectory(scoped)
	defer dir.Close()
	if e = dir.Load(ctx); e != nil {
		t.Fatal(e)
	}
	rt, ok := dir.Get(owner)
	if !ok {
		t.Fatal("主号未加载")
	}
	s := newServer(dir, nil)
	path := t.TempDir()
	if e = s.RestoreJobs(path); e != nil {
		t.Fatal(e)
	}
	s.guildDaily.Plan = feature.GuildPlan{Threshold: 500, Types: []string{"4"}}
	if e = s.setJob(rt, "guild-daily", true); e != nil {
		t.Fatal(e)
	}
	defer s.setJob(rt, "guild-daily", false)
	for pass := 0; pass < 2; pass++ {
		v, e := dir.Execute(ctx, rt, s.client, "guild-daily", s.runGuildDaily)
		if e != nil {
			t.Fatal(e)
		}
		r := v.(feature.GuildProgress)
		t.Log("累计", r.Progress, "任务", r.Items, "步骤", r.Notes, "异常", r.Issues, "已领", r.Claimed)
		if len(r.Notes)+len(r.Issues) == 0 && pass == 0 {
			t.Fatal("未触发步骤")
		}
		var saved guildDailyStore
		if e = saved.load(path); e != nil || !saved.Done[owner+"/4"] {
			t.Fatal("未记录本次尝试")
		}
		if pass == 1 && len(r.Issues)+len(r.Notes) != 0 {
			t.Fatal("重复执行")
		}
	}
}
