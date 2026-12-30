package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type guildJobPatch struct {
	Families     []string                  `json:"families"`
	IncludeOwner bool                      `json:"include_owner"`
	Members      map[string]guildJobMember `json:"members"`
	Jobs         map[string]*bool          `json:"jobs"`
}

func (s *Server) batchJobs(w http.ResponseWriter, r *http.Request) {
	var req guildJobPatch
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || len(req.Jobs) == 0 || len(req.Families) == 0 || len(req.Members) == 0 {
		writeError(w, 400, "请选择公会和任务")
		return
	}
	patch := make(map[string]bool)
	for job, on := range req.Jobs {
		if _, ok := s.repeatJob(job); !ok || on == nil {
			writeError(w, 400, "任务设置无效")
			return
		}
		patch[job] = *on
	}
	s.plans.Lock()
	targets := s.guildJobTargets(req)
	if len(targets) == 0 {
		s.plans.Unlock()
		writeError(w, 409, "成员或任务状态已变化，请重新确认")
		return
	}
	result, err := s.applyJobsLocked(targets, patch)
	s.plans.Unlock()
	if err != nil {
		writeError(w, 500, "任务计划未保存")
		return
	}
	writeJSON(w, 200, result)
}

// Resolve from the authenticated directory. The client snapshot is a
// precondition, never a source of authority for choosing accounts.
func (s *Server) guildJobTargets(req guildJobPatch) []*runtime.AccountRuntime {
	selected := make(map[string]bool)
	for _, family := range req.Families {
		if family == "" || family == "0" {
			return nil
		}
		selected[family] = false
	}
	var targets []*runtime.AccountRuntime
	for _, a := range s.dir.List() {
		if _, ok := selected[a.FamilyID]; !ok {
			continue
		}
		selected[a.FamilyID] = true
		if !req.IncludeOwner && a.ID == s.dir.GuildLeader(a.FamilyID) {
			continue
		}
		expected, ok := req.Members[a.ID]
		if !ok || expected.Family != a.FamilyID {
			return nil
		}
		for job := range req.Jobs {
			if slices.Contains(expected.Jobs, job) != s.plans.enabled[a.ID][job] {
				return nil
			}
		}
		rt, ok := s.dir.Get(a.ID)
		if !ok || rt.Snapshot().FamilyID != a.FamilyID {
			return nil
		}
		targets = append(targets, rt)
	}
	for _, found := range selected {
		if !found {
			return nil
		}
	}
	if len(targets) != len(req.Members) {
		return nil
	}
	return targets
}

type guildJobMember struct {
	Family string   `json:"family_id"`
	Jobs   []string `json:"jobs"`
}
