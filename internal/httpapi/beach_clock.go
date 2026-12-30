package httpapi

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
)

// The manual and scheduled group actions consume the same help quotas.
func (s *Server) beachGroup(ctx context.Context, ids, external []string) (any, error) {
	if !s.beachLock.TryLock() {
		return nil, errors.New("海滩互助正在执行")
	}
	defer s.beachLock.Unlock()
	return feature.AllBeachHelp(ctx, s.queue, ids, external)
}

func (s *Server) scheduledBeachHelp(ctx context.Context, signed map[string]bool) error {
	turn, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cfg, err := s.dir.Settings(turn)
	if err != nil {
		return errors.New("未能读取海滩互助配置")
	}
	key := "auto_beach_help"
	if signed != nil {
		key = "auto_sign_help"
	}
	if cfg[key] != "1" {
		return nil
	}
	var ids []string
	for _, member := range s.dir.List() {
		if signed == nil || signed[member.ID] && s.jobEnabled(member.ID, "auto-sign") {
			ids = append(ids, member.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = s.beachGroup(turn, ids, strings.Split(cfg["outbeachneedhelps"], ","))
	return err
}

func (s *Server) beachClock(ctx context.Context) {
	for ctx.Err() == nil {
		timer := time.NewTimer(untilNext(time.Now(), []int{4*60 + 5}))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err := s.scheduledBeachHelp(ctx, nil); err != nil && ctx.Err() == nil {
			log.Print("04:05 海滩互助未完成，请查看账号日志")
		}
	}
}
