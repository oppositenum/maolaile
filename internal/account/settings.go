package account

import (
	"context"
	"errors"
	"log"
	"time"
)

// Settings returns the non-sensitive activity and team configuration.
func (d *Directory) Settings(ctx context.Context) (map[string]string, error) {
	if d.store == nil {
		return nil, errors.New("未配置账号数据库")
	}
	return d.store.Settings(ctx)
}

func (d *Directory) SetSettings(ctx context.Context, values map[string]string) error {
	if d.store == nil {
		return errors.New("未配置账号数据库")
	}
	return d.store.SetSettings(ctx, values)
}

// RotateActivities advances one 14-day cycle per check, as in MakeActivity.
// An unset or invalid end time never initiates a write.
func (d *Directory) RotateActivities(ctx context.Context) error {
	if d.store == nil {
		return errors.New("未配置账号数据库")
	}
	return d.store.UpdateActivityDates(ctx, func(cfg map[string]string) {
		now := time.Now()
		const cycle = 14 * 24 * time.Hour
		pieceEnd, err := time.ParseInLocation(time.DateTime, cfg["piece_end_time"], time.Local)
		if err != nil {
			return
		} // Legacy MakeActivity requires a configured puzzle calendar.
		if now.After(pieceEnd) {
			cfg["piece_end_time"] = pieceEnd.Add(cycle).Format(time.DateTime)
		}
		activeEnd, err := time.ParseInLocation(time.DateTime, cfg["active_end_time"], time.Local)
		if err != nil || !now.After(activeEnd) {
			return
		}
		primary := map[string]string{"骰子活动": "海滩活动", "海滩活动": "汤圆活动", "汤圆活动": "水果大亨", "水果大亨": "骰子活动"}
		secondary := map[string]string{"小岛寻宝": "糖果树", "糖果树": "小岛寻宝"}
		first, second := primary[cfg["active_name"]], secondary[cfg["active_name2"]]
		if first == "" && second == "" {
			return
		}
		if first != "" {
			cfg["active_name"] = first
		}
		if second != "" {
			cfg["active_name2"] = second
		}
		cfg["active_end_time"] = activeEnd.Add(cycle).Format(time.DateTime)
	})
}

// RunActivityClock blocks until ctx is cancelled. Use one clock per service.
// Recompute the next local midnight after each check instead of assuming
// every calendar day has 24 hours.
func (d *Directory) RunActivityClock(ctx context.Context) {
	for ctx.Err() == nil {
		check, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := d.RotateActivities(check)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("更新活动日历失败 %v", err)
		}
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 2, 0, now.Location())
		if !now.Before(next) {
			next = next.AddDate(0, 0, 1)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
