package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
)

type guildDailyStore struct {
	mu   sync.Mutex
	path string
	Plan feature.GuildPlan `json:"plan"`
	Date string            `json:"date"`
	Done map[string]bool   `json:"done"`
}

func validGuildPlan(p feature.GuildPlan) bool {
	if p.Threshold < 0 || p.Threshold > 100000 || p.Spins < 0 || p.Spins > 100 || p.Types == nil {
		return false
	}
	for i, id := range p.Types {
		if !feature.GuildType(id).Available || slices.Contains(p.Types[:i], id) {
			return false
		}
	}
	return true
}
func (g *guildDailyStore) load(dir string) error {
	g.path = filepath.Join(dir, "guild-daily.json")
	g.Plan = feature.GuildPlan{Threshold: 500, Types: []string{}}
	raw, e := os.ReadFile(g.path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if json.Unmarshal(raw, g) != nil || !validGuildPlan(g.Plan) {
		return errors.New("公会日常计划格式异常")
	}
	return nil
}
func (g *guildDailyStore) save() error {
	raw, e := json.Marshal(g)
	if e != nil {
		return e
	}
	tmp := g.path + ".tmp"
	if e = os.WriteFile(tmp, raw, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, g.path)
}

func (s *Server) guildDailySettings(w http.ResponseWriter, r *http.Request) {
	g := &s.guildDaily
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Method == "PUT" {
		var req struct {
			Threshold *int64   `json:"threshold"`
			Spins     *int     `json:"spins"`
			Types     []string `json:"types"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Threshold == nil || req.Spins == nil {
			writeError(w, 400, "请完整填写公会日常计划")
			return
		}
		p := feature.GuildPlan{Threshold: *req.Threshold, Spins: *req.Spins, Types: req.Types}
		if !validGuildPlan(p) {
			writeError(w, 400, "公会日常参数无效")
			return
		}
		old := g.Plan
		g.Plan = p
		if e := g.save(); e != nil {
			g.Plan = old
			writeError(w, 500, "保存失败")
			return
		}
	}
	writeJSON(w, 200, struct {
		feature.GuildPlan
		Catalog []feature.GuildObjective `json:"catalog"`
	}{g.Plan, feature.GuildCatalog})
}

func (s *Server) runGuildDaily(ctx context.Context, session runtime.Session) (any, error) {
	return s.executeGuildPlan(ctx, session, false)
}
func (s *Server) executeGuildPlan(ctx context.Context, session runtime.Session, energyOnly bool) (any, error) {
	id := session.Account.ID
	g := &s.guildDaily
	g.mu.Lock()
	p := g.Plan
	g.mu.Unlock()
	cfg, e := s.dir.Settings(ctx)
	if e != nil {
		return nil, e
	}
	day := time.Now().Format(time.DateOnly)
	run := p
	if energyOnly {
		if !slices.Contains(p.Types, "2") {
			return nil, nil
		}
		run.Types = []string{"2"}
		run.ClaimOnly = "2"
		run.Spins = 0
	}
	run.Spins, e = s.remainingSpins(ctx, session, cfg, run.Spins)
	if e != nil {
		return nil, e
	}
	return feature.RunGuildPlan(ctx, session, run, cfg, func(kind string) (bool, error) {
		if !s.jobEnabled(id, "guild-daily") || ctx.Err() != nil {
			return false, fmt.Errorf("自动公会日常已停止")
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if day != time.Now().Format(time.DateOnly) || p.Threshold != g.Plan.Threshold || p.Spins != g.Plan.Spins || !slices.Equal(p.Types, g.Plan.Types) {
			return false, errors.New("日期或公会计划已变化，请等待下轮")
		}
		if g.Date != day || g.Done == nil {
			g.Date = day
			g.Done = map[string]bool{}
		}
		key := id + "/" + kind
		// Only energy collections can be retried without consuming inventory
		// or publishing another chat message. Keep the first key for old ledgers.
		if kind == "2" || kind == "4" {
			hour := time.Now().Format("15")
			if g.Done[key+"/hour/"+hour] {
				return false, nil
			}
			if !g.Done[key] {
				g.Done[key] = true
			}
			key += "/hour/" + hour
		}
		if g.Done[key] {
			return false, nil
		}
		g.Done[key] = true
		if e := g.save(); e != nil {
			delete(g.Done, key)
			return false, errors.New("未能记录公会任务，未执行")
		}
		return true, nil
	})
}

// The hook runs inside the same account queue. Never enqueue a second
// operation on a worker while it is still processing the draw.
func (s *Server) afterDraw(draw runtime.Action) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		v, e := draw(ctx, session)
		if runtime.OutcomeError(v, e) != nil || !s.jobEnabled(session.Account.ID, "guild-daily") {
			return v, e
		}
		result, ok := v.(map[string]any)
		rewards, _ := result["draw_rewards"].(*feature.DrawRewards)
		if !ok || result["drawn"] == 0 || rewards == nil {
			return v, e
		}
		daily, err := s.runGuildDaily(ctx, session)
		result["guild_daily"] = daily
		if issue := runtime.OutcomeError(daily, err); issue != nil {
			warnings, _ := result["warnings"].([]string)
			result["warnings"] = append(warnings, issue.Error())
		}
		return result, nil
	}
}
