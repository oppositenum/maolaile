package scheduler

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// Job runs until it completes or its account cancels it.
type Job func(ctx context.Context, progress *Progress) error

type task struct {
	progress Progress
	cancel   context.CancelFunc
}

// Scheduler runs named jobs for a single account.
type Scheduler struct {
	mu      sync.Mutex
	history map[string]Status
	tasks   map[string]*task
	closed  bool
	wg      sync.WaitGroup
}

func New() *Scheduler {
	return &Scheduler{history: make(map[string]Status), tasks: make(map[string]*task)}
}

// Start atomically replaces a running job of the same name.
func (s *Scheduler) Start(name string, job Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if old := s.tasks[name]; old != nil {
		old.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{cancel: cancel}
	t.progress.status = s.history[name]
	s.tasks[name] = t
	s.wg.Go(func() {
		defer cancel()
		if ctx.Err() == nil {
			if err := job(ctx, &t.progress); err != nil && ctx.Err() == nil {
				t.progress.Finish(err)
			}
		}
		s.mu.Lock()
		// The prior job can finish after its replacement has started.
		if s.tasks[name] == t {
			s.retire(name, t)
		}
		s.mu.Unlock()
	})
}

func (s *Scheduler) Stop(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.tasks[name]; t != nil {
		t.cancel()
		s.retire(name, t)
	}
}

// Close prevents new jobs and cancels all running jobs without waiting on
// callbacks that may themselves be queued on the account.
func (s *Scheduler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, t := range s.tasks {
		t.cancel()
	}
	clear(s.tasks)
}

// Wait joins job goroutines after Close.
func (s *Scheduler) Wait() {
	s.wg.Wait()
}

func (s *Scheduler) Running(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[name] != nil
}

func (s *Scheduler) Jobs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.tasks))
	for name := range s.tasks {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Caller holds s.mu. One-shot prizes are not retained indefinitely.
func (s *Scheduler) retire(name string, t *task) {
	delete(s.tasks, name)
	if strings.HasPrefix(name, "boss-prize/") {
		return
	}
	t.progress.mu.Lock()
	status := t.progress.status
	t.progress.mu.Unlock()
	status.NextRun = nil
	status.Running = false
	s.history[name] = status
}
