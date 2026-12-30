package httpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
)

// Coordinate outside account queues. Sharing one owner-scoped lock prevents
// two coordinated runs from reserving the same donor's surplus concurrently.
func (s *Server) materialExchange(ctx context.Context, id string, cfg map[string]string) (any, error) {
	day := time.Now().Format(time.DateOnly)
	s.materialLock.Lock()
	defer s.materialLock.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if day != time.Now().Format(time.DateOnly) {
		return nil, fmt.Errorf("排队期间日期变化，未补料")
	}
	// Other recipients can be ahead in the queue. Never use a revoked donor
	// list or a replaced activity while draining that backlog.
	live, err := s.dir.Settings(ctx)
	if err != nil {
		return nil, fmt.Errorf("无法复核补料配置")
	}
	for _, key := range []string{"active_name", "material_donors", "daily_beach_energy", "daily_steam_energy", "auto_material_exchange"} {
		if live[key] != cfg[key] {
			return nil, fmt.Errorf("补料设置已变更，请重新核对配置")
		}
	}
	if _, ok := s.dir.Get(id); !ok {
		return nil, fmt.Errorf("接收账号未绑定")
	}
	donors := strings.Split(cfg["material_donors"], ",")
	for _, raw := range donors {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if _, ok := s.dir.Get(strings.TrimSpace(raw)); !ok {
			return nil, fmt.Errorf("供料名单含当前主号未绑定的账号")
		}
	}
	return feature.ExchangeWithMaterials(ctx, s.queue, id, donors, cfg)
}
