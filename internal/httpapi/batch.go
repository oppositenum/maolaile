package httpapi

import (
	"context"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"net/http"
	"sync"
)

type outcome struct {
	ID     string `json:"id"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (s *Server) batch(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("name") == "approve-friends" || r.PathValue("name") == "police-enemy" || r.PathValue("name") == "gift-piece" {
		writeError(w, 400, "此操作仅支持单账号")
		return
	}
	q := r.URL.Query()
	family, scope := q.Get("familyId"), q.Get("scope")
	if !(family != "" && family != "0" && scope == "" || family == "" && scope == "all") {
		writeError(w, 400, "须明确指定单一公会或全部账号")
		return
	}
	action, ok := s.actionByName(r.PathValue("name"), r)
	if !ok {
		writeError(w, 404, "未知动作")
		return
	}
	var results []outcome
	var fill bool
	if r.PathValue("name") == "family-sign" {
		results = s.signBatch(r.Context(), family, signOptions(r))
	} else if r.PathValue("name") == "pull-animals" {
		var err error
		results, fill, err = s.manualGuildPull(r.Context(), s.animalMembers(family), family, q.Get("fill_leader"))
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
	} else {
		results = s.forAccounts(r.Context(), family, r.PathValue("name"), action)
	}
	if len(results) == 0 {
		writeError(w, 404, "没有匹配账号")
		return
	}
	response := map[string]any{"results": results}
	if r.PathValue("name") == "pull-animals" {
		response["fill_leader"] = fill
	}
	writeJSON(w, 200, response)
}
func (s *Server) forAccounts(ctx context.Context, family, name string, action runtime.Action) []outcome {
	if name == "cancel-pull" {
		return s.cancelBatch(ctx, family)
	}
	if name == "pull-animals" {
		return s.pullBatch(ctx, family)
	}
	if name == "family-sign" {
		return s.signBatch(ctx, family, feature.SignOptions{})
	}
	results := s.batchTargets(family)
	s.runRows(ctx, family, name, action, results, 8)
	return results
}
func (s *Server) batchTargets(family string) []outcome {
	var results []outcome
	for _, acct := range s.dir.List() {
		if family == "" || acct.FamilyID == family {
			results = append(results, outcome{ID: acct.ID})
		}
	}
	return results
}
func (s *Server) runRows(ctx context.Context, family, name string, action runtime.Action, results []outcome, limit int) {
	var wg sync.WaitGroup
	work := make(chan *outcome)
	for range min(limit, len(results)) {
		wg.Go(func() {
			for row := range work {
				if row.Error != "" {
					continue
				}
				if ctx.Err() != nil {
					row.Error = ctx.Err().Error()
					continue
				}
				rt, ok := s.dir.Get(row.ID)
				if !ok || family != "" && rt.Snapshot().FamilyID != family {
					row.Error = "账号或公会已变更"
					continue
				}
				if name == "scheduled-tasks" {
					row.Result = taskSummary(rt)
					continue
				}
				turn, cancel := context.WithTimeout(ctx, actionTimeout(name))
				value, err := s.dir.Execute(turn, rt, s.client, name, action)
				cancel()
				if err == nil {
					row.Result = value
				}
				if issue := runtime.OutcomeError(value, err); issue != nil {
					row.Error = issue.Error()
				}
			}
		})
	}
	for i := range results {
		work <- &results[i]
	}
	close(work)
	wg.Wait()
}

func signOptions(r *http.Request) feature.SignOptions {
	q := r.URL.Query()
	return feature.SignOptions{Upgrade: q.Get("upgrade") == "1", Shop: q.Get("shop") == "1"}
}

// The roster is fixed across both phases. No account waits inside its own
// queue for a teammate. A failed phase one is never replayed or expanded.
func (s *Server) signBatch(ctx context.Context, family string, opts feature.SignOptions) []outcome {
	rows := s.batchTargets(family)
	if !s.signLock.TryLock() {
		for i := range rows {
			rows[i].Error = "已有批量签到在执行"
		}
		return rows
	}
	defer s.signLock.Unlock()
	s.runRows(ctx, family, "sign-start", s.serialSign(feature.BeginSign), rows, 1)
	starts := map[string]feature.SignReceipt{}
	for i, row := range rows {
		if row.Error != "" {
			continue
		}
		start, ok := row.Result.(feature.SignReceipt)
		if !ok {
			rows[i].Error = "缺少签到回执"
			continue
		}
		starts[row.ID] = start
	}
	s.runRows(ctx, family, "family-sign", func(ctx context.Context, session runtime.Session) (any, error) {
		return opts.Finish(ctx, session, starts[session.Account.ID])
	}, rows, 5)
	return rows
}
