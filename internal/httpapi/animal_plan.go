package httpapi

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
)

type animalPair struct {
	Family    string `json:"family_id"`
	Enemy     string `json:"enemy_id"`
	Rows      string `json:"rows"`
	EnemyRows string `json:"enemy_rows"`
	Reason    string `json:"reason"`
}
type allocation struct {
	Pairs   []animalPair `json:"pairs"`
	Results []outcome    `json:"results"`
}

func (s *Server) allocate(ctx context.Context, apply bool) (allocation, error) {
	report := allocation{Pairs: []animalPair{}, Results: []outcome{}}
	if !s.animalLock.TryLock() {
		return report, errAnimalBusy
	}
	defer s.animalLock.Unlock()
	plan, err := s.dir.AnimalPlan(ctx)
	if err != nil {
		return report, errors.New("无法读取分配规则")
	}
	if err = validatePlan(&plan, apply); err != nil {
		return report, err
	}
	groups := map[string][]runtime.Snapshot{}
	for _, a := range s.dir.List() {
		if a.FamilyID != "" && a.FamilyID != "0" {
			groups[a.FamilyID] = append(groups[a.FamilyID], a)
		}
	}
	// Complete all reads before the first rule change. Never dispatch to a
	// remote installation or to a guild outside the signed-in owner's directory.
	matches := map[string]feature.AnimalMatchInfo{}
	ids := slices.Sorted(maps.Keys(groups))
	for _, id := range ids {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		members := groups[id]
		rep := slices.MaxFunc(members, func(a, b runtime.Snapshot) int {
			if len(a.ID) != len(b.ID) {
				return len(a.ID) - len(b.ID)
			}
			return strings.Compare(a.ID, b.ID)
		})
		row := s.animalStep(ctx, rep, "animal-match", feature.AnimalMatch)
		if row.Error != "" {
			report.Pairs = append(report.Pairs, animalPair{Family: id, Reason: "查询失败，未调整：" + row.Error})
			continue
		}
		matches[id] = row.Result.(feature.AnimalMatchInfo)
	}
	used := map[string]bool{}
	favorite := uidSet(plan.Favored)
	for _, id := range ids {
		m, ok := matches[id]
		if !ok || used[id] {
			continue
		}
		enemy := m.EnemyID
		pair := animalPair{Family: id, Enemy: enemy}
		other, found := matches[enemy]
		switch {
		case enemy == "":
			pair.Reason = "未找到对手"
		case len(groups[enemy]) == 0:
			pair.Reason = "对方公会不在当前主账号下，保留规则"
		case !found || other.EnemyID != id || used[enemy]:
			pair.Reason = "双方对阵未能核实，保留规则"
		default:
			used[id] = true
			used[enemy] = true
			switch {
			case favorite[id]:
				pair.Rows, pair.EnemyRows = "1,2,3,4,5,6", "0"
				pair.Reason = "本方优先"
			case favorite[enemy]:
				pair.Rows, pair.EnemyRows = "0", "1,2,3,4,5,6"
				pair.Reason = "对方优先"
			case m.Score < other.Score:
				pair.Rows, pair.EnemyRows = plan.Second, plan.First
				pair.Reason = "对方积分较高"
			default:
				pair.Rows, pair.EnemyRows = plan.First, plan.Second
				pair.Reason = "本方积分较高或相同"
			}
			if pair.Rows == "" || pair.EnemyRows == "" {
				pair.Reason = "两套规则尚未配置"
			}
		}
		report.Pairs = append(report.Pairs, pair)
	}
	if !apply {
		return report, nil
	}
	for _, p := range report.Pairs {
		if p.Rows == "" || p.EnemyRows == "" {
			continue
		}
		for _, id := range []string{p.Enemy, p.Family} {
			rows := p.Rows
			if id == p.Enemy {
				rows = p.EnemyRows
			}
			report.Results = append(report.Results, s.changeRows(ctx, groups[id], rows, true, 3)...)
		}
	}
	// Also clear lingering workers for previously disabled accounts.
	for _, id := range ids {
		if used[id] {
			continue
		}
		for _, a := range groups[id] {
			if a.PullRows == "0" {
				report.Results = append(report.Results, s.animalStep(ctx, a, "cancel-pull", feature.CancelActivePull(2)))
			}
		}
	}
	return report, nil
}

// Both timers belong to the owner, rather than a representative account.
// Read flags at the actual wall-clock slot, including after a service restart.
func (s *Server) animalClock(ctx context.Context) {
	for ctx.Err() == nil {
		now := time.Now()
		morning := now.Add(untilNext(now, []int{7*60 + 5}))
		periodic := pullWindow(now.Truncate(30 * time.Minute).Add(30 * time.Minute)).Add(time.Second)
		due := periodic
		if morning.Before(due) {
			due = morning
		}
		timer := time.NewTimer(time.Until(due))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		plan, err := s.dir.AnimalPlan(ctx)
		if err != nil {
			log.Print("无法读取公会定时规则")
			continue
		}
		turn, cancel := context.WithTimeout(ctx, 24*time.Minute)
		var rows []outcome
		if due.Equal(morning) && plan.Morning {
			var report allocation
			report, err = s.allocate(turn, true)
			rows = report.Results
		} else if due.Equal(periodic) && plan.Periodic {
			rows = s.pullBatch(turn, "")
		}
		cancel()
		if err != nil || slices.ContainsFunc(rows, func(r outcome) bool { return r.Error != "" }) {
			log.Print("公会自动拉取存在失败，请检查账号日志")
		}
	}
}
