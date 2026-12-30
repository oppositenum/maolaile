package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/guild"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/store"
)

// TestLive never logs in or reads stored game credentials. It checks the
// running console's anonymous routes and owner references in the real DB.
func TestLive(t *testing.T) {
	if os.Getenv("MAOLAILE_LIVE") != "1" {
		t.Skip("set MAOLAILE_LIVE=1 with the local server running")
	}
	cfg, err := config.Load("../../config.json")
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("live checks require a loopback IP address")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for _, group := range []struct {
		want  int
		paths []string
	}{
		{http.StatusOK, []string{"/", "/console.css", "/console.js", "/api/health"}},
		{http.StatusUnauthorized, []string{"/api/session", "/api/animals", "/api/accounts", "/api/settings", "/usr/getAllTokens", "/adm/status", "/api/families", "/api/system/logs", "/queryfamilyId", "/queryfamilyId2", "/getAllTokens", "/getServerLogs"}},
	} {
		for _, path := range group.paths {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+cfg.Listen+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != group.want {
				t.Errorf("%s returned %d, want %d", path, resp.StatusCode, group.want)
			}
		}
	}
	db, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"tokens", "config"} {
		var orphans int
		query := "SELECT COUNT(*) FROM " + table + ` AS child
    WHERE child.owner_id <> 0 AND NOT EXISTS (
      SELECT 1 FROM tokens AS owner
       WHERE owner.id=child.owner_id AND owner.owner_id=owner.id
       AND IFNULL(owner.state,1)=1)`
		if err = db.QueryRowContext(ctx, query).Scan(&orphans); err != nil {
			t.Fatal(err)
		}
		if orphans != 0 {
			t.Errorf("%s has %d invalid owner references", table, orphans)
		}
	}
	root := store.NewAccountStore(db)
	if cfg.KeyFile != "" {
		key := cfg.KeyFile
		if !filepath.IsAbs(key) {
			key = filepath.Join("../..", key)
		}
		if err = root.UseKey(key); err != nil {
			t.Fatal(err)
		}
	}
	owners, err := root.Owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range owners {
		if id == "" || id == "0" {
			t.Fatal("unassigned account loaded as owner")
		}
	}

	// Load the real production directory without starting background schedules.
	// Match exact membership, including the owner, against the live database.
	for _, id := range owners {
		scoped := root.ForOwner(id)
		dir := account.NewDirectory(scoped)
		defer dir.Close()
		if err := dir.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if _, ok := dir.Get(id); !ok {
			t.Fatal("主账号未载入")
		}
		rows, err := db.QueryContext(ctx, "SELECT id FROM tokens WHERE owner_id=? AND IFNULL(state,1)=1", id)
		if err != nil {
			t.Fatal(err)
		}
		expected := map[string]bool{}
		for rows.Next() {
			var member string
			if err := rows.Scan(&member); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			expected[member] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		list := dir.List()
		if len(list) != len(expected) {
			t.Fatal("账号数量与数据库不一致")
		}
		for _, a := range list {
			if !expected[a.ID] {
				t.Fatal("账号目录归属不一致")
			}
			if a.ID != id && !errors.Is(root.ForOwner(a.ID).CheckOwner(ctx, a.ID), store.ErrOwnership) {
				t.Fatal("子账号不应成为独立主号")
			}
		}
		if _, err := dir.Families(ctx); err != nil {
			t.Fatal(err)
		}
		server := newServer(dir, nil)
		verifyGuildJobs(t, newServer(dir, nil), id)
		if os.Getenv("MAOLAILE_LIVE_SIGN_SCHEDULE") == "1" {
			base := cfg.RunDir
			if !filepath.IsAbs(base) {
				base = filepath.Join("../..", base)
			}
			verifySignSchedule(t, server, filepath.Join(base, "owners", id, "jobs.json"))
		}
		ownerRT, _ := dir.Get(id)
		family := ownerRT.Snapshot().FamilyID
		if family != "" && family != "0" {
			if leader, e := server.pullLeader(family, ""); e != nil || leader != id {
				t.Fatal("缺省参数未启用主号公会补位")
			}
			if leader, e := server.pullLeader(family, "0"); e != nil || leader != "" {
				t.Fatal("严格模式不应补位")
			}
			if leader, e := server.pullLeader(family, "1"); e != nil || leader != id {
				t.Fatal("显式补位未启用")
			}
		}
		if leader, e := server.pullLeader("", ""); e != nil || leader != "" {
			t.Fatal("全部范围不应自动补位")
		}
		for _, a := range list {
			if a.FamilyID != family {
				if leader, e := server.pullLeader(a.FamilyID, ""); e != nil || leader != "" {
					t.Fatal("其他公会不应跟随主号")
				}
			}
		}
		plan, err := dir.AnimalPlan(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = validatePlan(&plan, plan.Morning); err != nil {
			t.Fatal(err)
		}
		// Check the production scheduler against the actual directory and
		// protection settings. Read each real runtime without calling the game.
		priority := uidSet(plan.Priority)
		var mu sync.Mutex
		var order []int
		guild.RunPullOrder(list, priority, id, func(i int) {
			rt, ok := dir.Get(list[i].ID)
			if !ok || rt.Snapshot().ID != list[i].ID {
				t.Error("调度目标已变更")
			}
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
		})
		if len(order) != len(list) || list[order[0]].ID != id {
			t.Fatal("调度数量或主号顺序错误")
		}
		seen := map[int]bool{}
		regularStarted := false
		for _, i := range order {
			if seen[i] {
				t.Fatal("重复调度")
			}
			seen[i] = true
			if list[i].ID == id {
				continue
			}
			if priority[list[i].ID] && regularStarted {
				t.Fatal("优先组尚未完成")
			}
			if !priority[list[i].ID] {
				regularStarted = true
			}
		}
		t.Log("owner periodic", plan.Periodic, "allocation", plan.Morning)
		if _, err := dir.Settings(ctx); err != nil {
			t.Fatal(err)
		}
		t.Logf("已验证 1 个主号、%d 个绑定账号及公会和设置查询", len(list)-1)
	}
}

// Use the loaded directory and a separate on-disk plan. Only schedule a future
// online check, then cancel it before it can run. Never load production jobs.
func verifyGuildJobs(t *testing.T, s *Server, owner string) {
	t.Helper()
	if err := s.RestoreJobs(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	on := true
	req := guildJobPatch{Members: make(map[string]guildJobMember), Jobs: map[string]*bool{"auto-online": &on}}
	groups := map[string]bool{}
	list := s.dir.List()
	for _, a := range list {
		if a.FamilyID == "" || a.FamilyID == "0" {
			continue
		}
		if !groups[a.FamilyID] {
			req.Families = append(req.Families, a.FamilyID)
			groups[a.FamilyID] = true
		}
		if a.ID != owner {
			req.Members[a.ID] = guildJobMember{a.FamilyID, a.Jobs}
		}
	}
	s.plans.Lock()
	defer s.plans.Unlock()
	targets := s.guildJobTargets(req)
	if len(targets) != len(req.Members) {
		t.Fatal("公会范围不一致")
	}
	for _, rt := range targets {
		if rt.ID() == owner {
			t.Fatal("默认包含了主号")
		}
	}
	t.Logf("批量配置范围 %d 个公会，排除主号后 %d 个账号", len(groups), len(targets))
	for _, a := range list {
		if a.ID == owner && groups[a.FamilyID] {
			req.IncludeOwner = true
			if len(s.guildJobTargets(req)) != 0 {
				t.Fatal("未拒绝缺少主号的旧名单")
			}
			req.Members[owner] = guildJobMember{a.FamilyID, a.Jobs}
			targets = s.guildJobTargets(req)
			if len(targets) != len(req.Members) {
				t.Fatal("包含主号时范围不一致")
			}
		}
	}
	if len(targets) == 0 || untilNext(time.Now(), dailySlots["auto-online"]) < 5*time.Minute {
		return
	}
	// Limit state changes to one real account.
	rt, ok := s.dir.Get(owner)
	if !ok || !groups[rt.Snapshot().FamilyID] {
		return
	}
	for i, target := range targets {
		if target != rt {
			continue
		}
		check := func(enabled bool, want int) {
			t.Helper()
			got, err := s.applyJobsLocked(targets[i:i+1], map[string]bool{"auto-online": enabled})
			if err != nil || got.Accounts != want || got.Jobs != want {
				t.Fatalf("开关变更数量异常 %v %v", got, err)
			}
			if (len(rt.Snapshot().Jobs) > 0) != enabled {
				t.Fatal("调度状态异常")
			}
			raw, err := os.ReadFile(s.plans.path)
			var saved map[string]map[string]bool
			if err != nil || json.Unmarshal(raw, &saved) != nil || saved[owner]["auto-online"] != enabled {
				t.Fatal("持久化状态异常")
			}
		}
		check(true, 1)
		if len(s.guildJobTargets(req)) != 0 {
			t.Fatal("未拒绝过期任务状态")
		}
		check(true, 0)
		check(false, 1)
		t.Log("主号在线检查开启、重复开启、关闭及落盘通过")
		return
	}
}

// Exercise registration and cancellation using the actual opted-in roster.
// Read only the auto-sign flag, never start interval jobs or invoke a game action.
func verifySignSchedule(t *testing.T, s *Server, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]map[string]bool
	if err = json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	due := now.Add(untilNext(now, dailySlots["auto-sign"]))
	if due.Sub(now) < 10*time.Minute {
		t.Fatal("离实际签到过近，跳过挂载")
	}
	var ids []string
	for _, a := range s.dir.List() {
		if saved[a.ID]["auto-sign"] {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		t.Fatal("没有真实自动签到计划")
	}
	action, _ := s.repeatJob("auto-sign")
	for _, id := range ids {
		rt, _ := s.dir.Get(id)
		s.start(rt, "auto-sign", action)
		defer rt.StopJob("auto-sign")
	}
	var group *signRound
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		s.signRounds.mu.Lock()
		r := s.signRounds.rounds[due.Unix()]
		if r != nil && r.remaining == len(ids) {
			group = r
		}
		s.signRounds.mu.Unlock()
		if group != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if group == nil {
		t.Fatal("本轮账号未全部注册")
	}
	for _, id := range ids {
		rt, _ := s.dir.Get(id)
		rt.StopJob("auto-sign")
	}
	for _, ch := range []chan struct{}{group.ready, group.finished} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("取消后仍有账号等待")
		}
	}
	if len(group.signed) != 0 {
		t.Fatal("意外执行签到")
	}
	t.Logf("已核对 %d 个自动签到计划，下一轮 %s，取消后两阶段均已退出", len(ids), due.Format("15:04"))
}
