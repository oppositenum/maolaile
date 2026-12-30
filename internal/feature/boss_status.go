package feature

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// BossStatus reads the same lists as the corresponding actions. Never probe
// eligibility by claiming a cannon, summoning a boss, or entering an attack.
func BossStatus(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	report := map[string]any{"id": s.Account.ID}
	var unavailable []string
	resources, err := reportState(ctx, s, "bossCannon", "summonBossStone")
	if err != nil {
		return nil, err
	}
	for _, f := range []struct{ key, name, label string }{
		{"bossCannon", "boss_cannon", "炮弹"}, {"summonBossStone", "summon_boss_stone", "召唤石"},
	} {
		if n := reportNumber(resources[f.key]); n != nil && *n >= 0 {
			report[f.name] = *n
		} else {
			unavailable = append(unavailable, f.label)
		}
	}
	body, err := call(ctx, s, "getMyBoss", nil)
	if err != nil {
		return nil, err
	}
	if bossFailed(body) {
		unavailable = append(unavailable, "自己的龙")
	} else if raw, exists := body["boss"]; !exists {
		unavailable = append(unavailable, "自己的龙（未返回 boss 字段）")
	} else if raw == nil {
		report["note"] = "当前没有自己的龙"
	} else {
		boss, _ := raw.(map[string]any)
		id := bossIdentifier(boss["id"])
		if id != "" {
			report["boss_id"] = id
		} else {
			unavailable = append(unavailable, "龙编号")
		}
		if hp := reportNumber(boss["leftHp"]); hp != nil && *hp >= 0 {
			report["hp"] = *hp
		} else {
			unavailable = append(unavailable, "龙剩余血量")
		}
	}
	prizes, err := bossPrizes(ctx, s)
	if err != nil {
		unavailable = append(unavailable, "可领龙奖励")
	} else {
		report["prize_ids"] = prizes
		report["prize_count"] = len(prizes)
	}
	bosses, err := helpBosses(ctx, s)
	if err != nil {
		unavailable = append(unavailable, "助战龙")
	} else {
		entries := make([]string, 0, len(bosses))
		group := s.Account.HitBossNums
		if group < 1 {
			group = 5
		}
		for _, boss := range bosses {
			hint := "没有匹配的助战方案"
			if _, cost := helpPlan(group, boss.LeftHP); cost > 0 {
				hint = fmt.Sprintf("助战计划 %.0f 发", cost)
			} else if boss.LeftHP >= 1150 {
				hint = "单轮助战 5 发"
			}
			entries = append(entries, fmt.Sprintf("%s · 剩余 %.0f 血 · %s 到期 · %s", boss.ID, boss.LeftHP, boss.Expires.Format("01-02 15:04:05 MST"), hint))
		}
		report["help_bosses"] = entries
		report["help_count"] = len(entries)
	}
	if len(unavailable) > 0 {
		report["unavailable"] = unavailable
	}
	return report, ctx.Err()
}

func bossIdentifier(v any) string {
	switch id := v.(type) {
	case string:
		if id != "" && id != "0" {
			return id
		}
	case float64:
		if id > 0 && id <= 1<<53-1 && id == float64(int64(id)) {
			return strconv.FormatInt(int64(id), 10)
		}
	}
	return ""
}

func bossPrizes(ctx context.Context, s runtime.Session) ([]string, error) {
	body, err := call(ctx, s, "getBossPrizeList", nil)
	if err != nil {
		return nil, err
	}
	rows, ok := body["bossPrizeList"].([]any)
	if !ok || bossFailed(body) {
		return nil, fmt.Errorf("未取得龙奖励列表")
	}
	ids := make([]string, 0, len(rows))
	seen := make(map[string]bool)
	for _, v := range rows {
		row, _ := v.(map[string]any)
		id := bossIdentifier(row["bossID"])
		if id == "" {
			return nil, fmt.Errorf("龙奖励列表缺少有效的龙 ID")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids, nil
}

type helpBoss struct {
	ID      string
	LeftHP  float64
	Expires time.Time
}

func helpBosses(ctx context.Context, s runtime.Session) ([]helpBoss, error) {
	body, err := call(ctx, s, "getBossHelpList", nil)
	if err != nil {
		return nil, err
	}
	rows, ok := body["bossHelpList"].([]any)
	if !ok || bossFailed(body) {
		return nil, fmt.Errorf("未取得助战龙列表")
	}
	now := time.Now()
	seen := make(map[string]bool)
	bosses := make([]helpBoss, 0, len(rows))
	for _, item := range rows {
		row, _ := item.(map[string]any)
		boss, _ := row["boss"].(map[string]any)
		hp := reportNumber(boss["leftHp"])
		if hp == nil {
			return nil, fmt.Errorf("助战龙缺少剩余血量")
		}
		if *hp <= 0 {
			continue
		}
		born := reportNumber(boss["time"])
		if born == nil || *born <= 0 {
			return nil, fmt.Errorf("助战龙缺少有效时间")
		}
		expires := time.UnixMilli(*born).Add(4 * time.Hour)
		if !now.Before(expires) {
			continue
		}
		id := bossIdentifier(boss["id"])
		if id == "" {
			return nil, fmt.Errorf("助战龙缺少有效编号")
		}
		if !seen[id] {
			seen[id] = true
			bosses = append(bosses, helpBoss{ID: id, LeftHP: float64(*hp), Expires: expires})
		}
	}
	return bosses, nil
}
