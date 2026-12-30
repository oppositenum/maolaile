package httpapi

import (
	"context"
	"errors"
	"github.com/oppositenum/maolaile/internal/guild"
	"slices"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

var errAnimalBusy = errors.New("正在执行拉动物或公会分配，请稍后再试")

func cleanRows(raw string) (string, error) {
	rows := feature.NormalizePullRows(strings.ReplaceAll(strings.TrimSpace(raw), "，", ","))
	if rows == "0" || rows == "" {
		return rows, nil
	}
	var parts []string
	for _, part := range strings.Split(rows, ",") {
		part = strings.TrimSpace(part)
		if len(part) != 1 || part[0] < '1' || part[0] > '6' {
			return "", errors.New("拉取规则须为 0 或 1 至 6 行")
		}
		if !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ","), nil
}
func validatePlan(p *store.AnimalPlan, require bool) error {
	var err error
	if p.First, err = cleanRows(p.First); err != nil {
		return err
	}
	if p.Second, err = cleanRows(p.Second); err != nil {
		return err
	}
	if require && (p.First == "" || p.Second == "" || p.First == "0" && p.Second == "0") {
		return errors.New("请配置两套分配规则，不能同时停拉")
	}
	return nil
}

func uidSet(ids string) map[string]bool {
	m := map[string]bool{}
	for _, id := range strings.Split(ids, ",") {
		if id = strings.TrimSpace(id); id != "" {
			m[id] = true
		}
	}
	return m
}

func (s *Server) pullGroup(ctx context.Context, group []runtime.Snapshot, priority, leader string) []outcome {
	first := uidSet(priority)
	action := feature.PullAnimals
	if leader != "" {
		action = feature.PullWithLeader(leader)
	}
	results := make([]outcome, len(group))
	guild.RunPullOrder(group, first, leader, func(i int) {
		results[i] = s.animalStep(ctx, group[i], "pull-animals", action)
	})
	s.verifyAnimalBatch(ctx, group, results, false)
	return results
}
func (s *Server) animalStep(ctx context.Context, a runtime.Snapshot, name string, action runtime.Action) outcome {
	row := outcome{ID: a.ID}
	rt, ok := s.dir.Get(a.ID)
	if !ok || rt.Snapshot().FamilyID != a.FamilyID {
		row.Error = "账号或公会已变更"
		return row
	}
	turn, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	v, err := s.dir.Execute(turn, rt, s.client, name, func(ctx context.Context, session runtime.Session) (any, error) {
		if session.Account.FamilyID != a.FamilyID {
			return nil, errors.New("公会已变更")
		}
		return action(ctx, session)
	})
	row.Result = v
	if issue := runtime.OutcomeError(v, err); issue != nil {
		row.Error = issue.Error()
	}
	return row
}
func (s *Server) animalMembers(family string) []runtime.Snapshot {
	return slices.DeleteFunc(s.dir.List(), func(a runtime.Snapshot) bool { return family != "" && a.FamilyID != family })
}

// Missing mode is the original console's request. Apply the default here,
// not in the browser. Explicit strict mode and non-guild scopes stay strict.
func (s *Server) pullLeader(family, mode string) (string, error) {
	switch mode {
	case "0":
		return "", nil
	case "", "1":
		leader := s.dir.GuildLeader(family)
		if mode == "1" && leader == "" {
			return "", errors.New("补位仅适用于主账号所在公会")
		}
		return leader, nil
	default:
		return "", errors.New("未知公会补位设置")
	}
}
func (s *Server) manualGuildPull(ctx context.Context, group []runtime.Snapshot, family, mode string) ([]outcome, bool, error) {
	leader, err := s.pullLeader(family, mode)
	if err != nil {
		return nil, false, err
	}
	for _, member := range group {
		if family != "" && member.FamilyID != family {
			return nil, false, errors.New("公会范围已变更")
		}
	}
	return s.guildPull(ctx, group, leader), leader != "", nil
}
func (s *Server) pullBatch(ctx context.Context, family string) []outcome {
	return s.guildPull(ctx, s.animalMembers(family), "")
}
func (s *Server) guildPull(ctx context.Context, group []runtime.Snapshot, leader string) []outcome {
	if !s.animalLock.TryLock() {
		return failedGroup(group, errAnimalBusy.Error())
	}
	defer s.animalLock.Unlock()
	plan, err := s.dir.AnimalPlan(ctx)
	if err != nil {
		return failedGroup(group, "未读取到公会规则")
	}
	return s.pullGroup(ctx, group, plan.Priority, leader)
}
func failedGroup(group []runtime.Snapshot, msg string) []outcome {
	rows := make([]outcome, len(group))
	for i, a := range group {
		rows[i] = outcome{ID: a.ID, Error: msg}
	}
	return rows
}

// Save the rule for every selected account before cancelling any existing pull.
// A failed cancellation never authorizes a second write to that account.
func (s *Server) changeRows(ctx context.Context, group []runtime.Snapshot, rows string, repull bool, tries int) []outcome {
	out := make([]outcome, len(group))
	failed := false
	for i, a := range group {
		out[i] = outcome{ID: a.ID}
		rt, ok := s.dir.Get(a.ID)
		if !ok || rt.Snapshot().FamilyID != a.FamilyID {
			out[i].Error = "账号或公会已变更"
			failed = true
			continue
		}
		if _, err := s.dir.SetPullRows(ctx, a.ID, rows); err != nil {
			out[i].Error = "保存规则失败"
			failed = true
			continue
		}
		out[i].Result = map[string]any{"pull_rows": rows, "reason": "规则已保存"}
	}
	if !repull || failed {
		if failed {
			for i := range out {
				if out[i].Error == "" {
					out[i].Result = map[string]any{"pull_rows": rows, "reason": "规则已保存，部分账号失败，未重拉"}
				}
			}
		}
		return out
	}
	var ready []runtime.Snapshot
	var indices []int
	for i, a := range group {
		out[i] = s.animalStep(ctx, a, "cancel-pull", feature.CancelActivePull(tries))
		if out[i].Error == "" && rows != "0" {
			ready = append(ready, a)
			indices = append(indices, i)
		}
	}
	for i, v := range s.pullGroup(ctx, ready, "", "") {
		out[indices[i]] = v
	}
	return out
}

// Serialize mutations to the same guild board. Read the final roster through
// a participating account and check only the selected members of this owner.
func (s *Server) cancelBatch(ctx context.Context, family string) []outcome {
	group := s.animalMembers(family)
	if !s.animalLock.TryLock() {
		return failedGroup(group, errAnimalBusy.Error())
	}
	defer s.animalLock.Unlock()
	out := make([]outcome, len(group))
	for i, a := range group {
		out[i] = s.animalStep(ctx, a, "cancel-pull", feature.CancelPull)
	}
	s.verifyAnimalBatch(ctx, group, out, true)
	return out
}

func (s *Server) verifyAnimalBatch(ctx context.Context, group []runtime.Snapshot, out []outcome, cancel bool) {
	byFamily := map[string][]int{}
	for i, a := range group {
		if a.FamilyID != "" && a.FamilyID != "0" {
			byFamily[a.FamilyID] = append(byFamily[a.FamilyID], i)
		}
	}
	for _, indices := range byFamily {
		var roster feature.AnimalRoster
		checks := 0
		for _, i := range indices {
			if out[i].Error != "" {
				continue
			}
			check := s.animalStep(ctx, group[i], "verify-animals", feature.ReadAnimalRoster)
			checks++
			if check.Error == "" {
				roster, _ = check.Result.(feature.AnimalRoster)
				break
			}
			if checks == 2 {
				break
			}
		}
		for _, i := range indices {
			if out[i].Error != "" {
				continue
			}
			seat := roster[group[i].ID]
			if cancel {
				if roster == nil {
					out[i].Error = "公会队伍最终复查失败"
				} else if seat.Row != "" {
					out[i].Error = "公会最终复查仍在第 " + seat.Row + " 行"
				}
				if out[i].Error != "" {
					out[i].Result = nil
				}
				continue
			}
			result, ok := out[i].Result.(map[string]any)
			if !ok {
				continue
			}
			if roster != nil {
				result["own_row"] = seat.Row
				result["final_checked"] = true
			}
			if result["pulled"] != true {
				continue
			}
			if roster == nil || seat.Row != result["row"] || seat.FoodID != result["food_id"] {
				result["pulled"] = false
				delete(result, "filled")
				delete(result, "reason")
				out[i].Error = "公会最终复查未确认本人在目标队伍"
			}
		}
	}
}
