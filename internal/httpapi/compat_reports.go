package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
)

func (s *Server) compatibilityReports(mux *http.ServeMux) {
	for _, page := range []string{"/ctrl.html", "/maolaile.html", "/familyEnergy.html", "/familyBossCannon.html", "/familyDayTask.html", "/userInfo.html"} {
		mux.HandleFunc("GET "+page, s.console)
	}
	mux.HandleFunc("GET /getAllTokens", func(w http.ResponseWriter, r *http.Request) {
		rows := []map[string]string{}
		for _, a := range s.dir.List() {
			rows = append(rows, map[string]string{"id": a.ID, "name": a.Name, "familyId": a.FamilyID})
		}
		writeJSON(w, 200, rows)
	})
	mux.HandleFunc("GET /queryfamilyId", s.families)
	mux.HandleFunc("GET /queryfamilyId2", s.families)
	mux.HandleFunc("GET /api/families", s.families)
	mux.HandleFunc("GET /setPullRowsCount", s.legacyPullRows)
	mux.HandleFunc("GET /setFamilyCount", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		count, err := strconv.Atoi(q.Get("input"))
		if err != nil {
			http.Error(w, "次数无效", 400)
			return
		}
		s.legacyText(w, s.dir.SetFamilyDraw(r.Context(), q.Get("familyId"), count))
	})
	mux.HandleFunc("GET /searchFamily", s.familySummary)
	mux.HandleFunc("GET /searchFamily2", s.familySummary)
	mux.HandleFunc("GET /getServerLogs", s.recentLogs)
	mux.HandleFunc("GET /api/system/logs", s.recentLogs)
}

func (s *Server) families(w http.ResponseWriter, r *http.Request) {
	families, err := s.dir.Families(r.Context())
	if err != nil {
		writeError(w, 500, "公会列表读取失败")
		return
	}
	if r.URL.Path == "/queryfamilyId" {
		ids := []string{}
		for _, f := range families {
			ids = append(ids, f.ID)
		}
		writeJSON(w, 200, ids)
		return
	}
	writeJSON(w, 200, families)
}

func displayCount(n *int64) string {
	if n == nil {
		return "未知"
	}
	return strconv.FormatInt(*n, 10)
}
func (s *Server) familySummary(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if r.URL.Path == "/searchFamily2" {
		family := id
		id = ""
		for _, a := range s.dir.List() {
			if family != "" && a.FamilyID == family {
				id = a.ID
				break
			}
		}
	}
	rt, ok := s.dir.Get(id)
	if !ok {
		s.legacyText(w, account.ErrNotFound)
		return
	}
	value, err := s.dir.Execute(r.Context(), rt, s.client, "family-report", feature.FamilyReport)
	if err != nil {
		s.legacyText(w, err)
		return
	}
	report := value.(feature.GuildReport)
	if r.URL.Path == "/usr/searchFamily" {
		enemyID, _ := strconv.ParseInt(report.EnemyID, 10, 64)
		writeJSON(w, 200, map[string]any{"familyName": report.EnemyName, "familyId": enemyID, "timeFlushList": report.FlushTimes, "todayAnimals": strings.Join(report.Animals.Today, " "), "todayEnemyAnimals": strings.Join(report.Animals.Enemy, " ")})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "当前能量 %s\n%s\n邮件能量储备 %s｜幸运转盘次数 %s\n%s【%s】\n%s\n%s\n%s\n%s",
		displayCount(report.Energy), strings.Join(report.RankScores, "｜"), displayCount(report.MailEnergy), displayCount(report.WheelTimes),
		strings.Join(report.FlushTimes, ","), report.EnemyID, strings.Join(report.Animals.Today, " "), strings.Join(report.Animals.Enemy, " "), report.Animals.Note, strings.Join(report.Laba, " "))
}

func (s *Server) recentLogs(w http.ResponseWriter, r *http.Request) {
	type record struct {
		ID string `json:"id"`
		runtime.Entry
	}
	entries := []record{}
	for _, a := range s.dir.List() {
		if rt, ok := s.dir.Get(a.ID); ok {
			for _, row := range rt.Logs() {
				entries = append(entries, record{a.ID, row})
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Time.After(entries[j].Time) })
	entries = entries[:min(100, len(entries))]
	if r.URL.Path == "/getServerLogs" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, row := range entries[:min(20, len(entries))] {
			fmt.Fprintf(w, "%s %s %s ok=%t %dms\n", row.Time.Format("15:04:05"), row.ID, row.Action, row.OK, row.Duration)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"logs": entries})
}

func legacyReportRows(results []outcome) []map[string]string {
	rows := []map[string]string{}
	for _, row := range results {
		entry := map[string]string{"user_id": row.ID, "key": row.ID, "value": "读取失败"}
		switch r := row.Result.(type) {
		case feature.EnergyReport:
			entry["key"] = r.Name + "(" + r.ID + ")"
			entry["value"] = fmt.Sprintf("日摇:%s,可用:%s,邮件:%s,幸运转盘:%s,🌟:%s,召唤石:%s,炮弹:%s", displayCount(r.DayDraw), displayCount(r.Energy), displayCount(r.MailEnergy), displayCount(r.WheelTimes), displayCount(r.Star), displayCount(r.SummonStone), displayCount(r.BossCannon))
		case feature.TaskReport:
			entry["key"] = r.Name + "(" + r.ID + ")🌟" + displayCount(r.Star)
			entry["value"] = strings.Join(r.Pending, "、")
		}
		rows = append(rows, entry)
	}
	return rows
}
