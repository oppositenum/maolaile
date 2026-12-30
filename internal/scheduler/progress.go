package scheduler

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Progress belongs to one generation of a job. A replaced callback cannot
// update the state of its successor.
type Progress struct {
	mu     sync.Mutex
	status Status
}

type Status struct {
	Name      string     `json:"name"`
	Enabled   bool       `json:"enabled"`
	Running   bool       `json:"running"`
	NextRun   *time.Time `json:"next_run"`
	LastRun   *time.Time `json:"last_run"`
	LastError string     `json:"last_error"`
}

func (p *Progress) WaitUntil(ctx context.Context, due time.Time) error {
	p.mu.Lock()
	p.status.NextRun = &due
	p.mu.Unlock()
	timer := time.NewTimer(time.Until(due))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func (p *Progress) Begin() {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.NextRun = nil
	p.status.LastRun = &now
	p.status.Running = true
}

func (p *Progress) Finish(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.Running = false
	p.status.LastError = ""
	if err != nil {
		p.status.LastError = err.Error()
	}
}

func (s *Scheduler) Statuses(names []string) []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(names)+len(s.tasks))
	for _, name := range names {
		if s.tasks[name] == nil {
			status := s.history[name]
			status.Name = name
			out = append(out, status)
		}
	}
	for name, t := range s.tasks {
		t.progress.mu.Lock()
		status := t.progress.status
		t.progress.mu.Unlock()
		status.Name = name
		status.Enabled = true
		out = append(out, status)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
