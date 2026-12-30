package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/scheduler"
)

// Each prize is bound to an account and a boss. Waiting never occupies
// the account worker. Cancellation at shutdown leaves the due time on disk.
type pendingPrizes struct {
	sync.Mutex
	path string
	due  map[string]map[string]time.Time
}

func (s *Server) restorePrizes(dir string) error {
	p := &s.prizes
	p.Lock()
	defer p.Unlock()
	p.path = filepath.Join(dir, "prizes.json")
	p.due = make(map[string]map[string]time.Time)
	raw, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &p.due); err != nil {
		return err
	}
	if p.due == nil {
		return errors.New("龙奖励计划为空值")
	}
	for id, list := range p.due {
		rt, ok := s.dir.Get(id)
		if !ok {
			delete(p.due, id)
			continue
		}
		for boss, due := range list {
			s.startPrize(rt, boss, due)
		}
	}
	return p.save()
}

func (p *pendingPrizes) save() error {
	raw, err := json.Marshal(p.due)
	if err != nil {
		return err
	}
	if err = os.WriteFile(p.path+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(p.path+".tmp", p.path)
}

func (s *Server) schedulePrize(ctx context.Context, id, boss string, due time.Time) error {
	p := &s.prizes
	p.Lock()
	defer p.Unlock()
	rt, ok := s.dir.Get(id)
	if !ok || p.due == nil || boss == "" {
		return fmt.Errorf("无法登记龙奖励")
	}
	if p.due[id] == nil {
		p.due[id] = make(map[string]time.Time)
	}
	if _, exists := p.due[id][boss]; exists {
		return nil
	}
	p.due[id][boss] = due
	if err := p.save(); err != nil {
		delete(p.due[id], boss)
		return err
	}
	s.startPrize(rt, boss, due)
	return nil
}

func (s *Server) startPrize(rt *runtime.AccountRuntime, boss string, due time.Time) {
	rt.StartJob("boss-prize/"+boss, func(ctx context.Context, progress *scheduler.Progress) error {
		if err := progress.WaitUntil(ctx, due); err != nil {
			return err
		}
		progress.Begin()
		turn, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		_, err := s.dir.Execute(turn, rt, s.client, "claim-boss-prize", feature.ClaimBossPrize(boss))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		progress.Finish(err)
		// Do not automatically retry an uncertain write. Manual claim remains available.
		s.removePrize(rt.ID(), boss)
		return err
	})
}

func (s *Server) removePrize(id, boss string) {
	p := &s.prizes
	p.Lock()
	defer p.Unlock()
	if len(p.due[id]) == 0 {
		return
	}
	delete(p.due[id], boss)
	if boss == "" || len(p.due[id]) == 0 {
		delete(p.due, id)
	}
	if err := p.save(); err != nil {
		log.Printf("清理龙奖励计划失败 %v", err)
	}
}
