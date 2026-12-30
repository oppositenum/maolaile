package feature

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// Missing values must stay distinct from an actual zero on a guild report.
type EnergyReport struct {
	DrawLimit   *int   `json:"draw_limit,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	FamilyID    string `json:"family_id"`
	DayDraw     *int64 `json:"day_draw"`
	Energy      *int64 `json:"energy"`
	MailEnergy  *int64 `json:"mail_energy"`
	WheelTimes  *int64 `json:"wheel_times"`
	Star        *int64 `json:"star"`
	SummonStone *int64 `json:"summon_boss_stone"`
	BossCannon  *int64 `json:"boss_cannon"`
}

func reportNumber(raw any) *int64 {
	if f, ok := raw.(float64); ok {
		n := int64(f)
		if float64(n) != f {
			return nil
		}
		return &n
	}
	n, err := strconv.ParseInt(fmt.Sprint(raw), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func reportState(ctx context.Context, s runtime.Session, fields ...string) (map[string]any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	data, err := s.Game.State(ctx, fields...)
	if err != nil {
		return nil, err
	}
	if data == nil || data["error"] != nil && idString(data["error"]) != "0" {
		return nil, fmt.Errorf("游戏服未返回有效账号状态")
	}
	return data, nil
}

func reportMailEnergy(ctx context.Context, s runtime.Session) *int64 {
	data, err := call(ctx, s, "getMailList", nil)
	if err != nil || data["error"] != nil && idString(data["error"]) != "0" {
		return nil
	}
	mails, ok := data["mailList"].([]any)
	if !ok {
		return nil
	}
	return mailEnergy(mails)
}
func mailEnergy(mails []any) *int64 {
	var total int64
	for _, raw := range mails {
		mail, ok := raw.(map[string]any)
		if !ok {
			return nil
		}
		for _, attachment := range asList(mail["attachments"]) {
			item, _ := attachment.(map[string]any)
			if idString(item["type"]) != "2" {
				continue
			}
			params := asList(item["params"])
			if len(params) == 0 {
				return nil
			}
			for _, param := range params {
				n := reportNumber(param)
				if n == nil {
					return nil
				}
				total += *n
			}
			break // As in the old console, count the first energy attachment per mail.
		}
	}
	return &total
}

func energyReport(ctx context.Context, s runtime.Session, data map[string]any) EnergyReport {
	wheel, _ := data["wheelUpgradeItem"].(map[string]any)
	return EnergyReport{
		ID: s.Account.ID, Name: s.Account.Name, FamilyID: s.Account.FamilyID,
		DayDraw: reportNumber(data["dayDraw"]), Energy: reportNumber(data["energy"]),
		MailEnergy: reportMailEnergy(ctx, s), WheelTimes: reportNumber(wheel["174"]), Star: reportNumber(data["star"]),
		SummonStone: reportNumber(data["summonBossStone"]), BossCannon: reportNumber(data["bossCannon"]),
	}
}

func FamilyEnergy(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "dayDraw", "energy")
	if err != nil {
		return nil, err
	}
	report := energyReport(ctx, s, data)
	if report.Energy == nil {
		return nil, fmt.Errorf("未返回能量数据")
	}
	return report, ctx.Err()
}

type TaskReport struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	FamilyID  string   `json:"family_id"`
	Star      *int64   `json:"star"`
	Pending   []string `json:"pending"`
	Available []string `json:"available"`
	Claimed   int      `json:"claimed"`
}

func FamilyDayTask(ctx context.Context, s runtime.Session) (any, error) {
	return reportTasks(ctx, s, false)
}
func ClaimFamilyDayTask(ctx context.Context, s runtime.Session) (any, error) {
	return reportTasks(ctx, s, true)
}

func reportTasks(ctx context.Context, s runtime.Session, claim bool) (any, error) {
	data, err := reportState(ctx, s, "familyDayTask")
	if err != nil {
		return nil, err
	}
	tasks, ok := data["familyDayTask"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("未返回公会每日任务")
	}
	report := TaskReport{ID: s.Account.ID, Name: s.Account.Name, FamilyID: s.Account.FamilyID, Star: reportNumber(data["star"]), Pending: []string{}, Available: []string{}}
	var ids []string
	for key := range tasks {
		ids = append(ids, key)
	}
	sort.Strings(ids)
	var progress GuildProgress
	for _, id := range ids {
		task, _ := tasks[id].(map[string]any)
		count, prize := reportNumber(task["count"]), reportNumber(task["prize"])
		if count == nil || prize == nil || *count < 0 || *prize < 0 {
			return nil, fmt.Errorf("公会每日任务数据不完整")
		}
		item := GuildItem{id, *count, *prize > 0}
		progress.Items = append(progress.Items, item)
		if item.Claimed {
			continue
		}
		name := GuildType(id).Label
		if !item.ready() {
			report.Pending = append(report.Pending, name)
		} else if !claim {
			report.Available = append(report.Available, name)
		}
	}
	if claim {
		confirmed, e := claimGuildReady(ctx, s, progress)
		report.Claimed = confirmed.Claimed
		if e == nil {
			for _, item := range confirmed.Items {
				if item.ready() {
					report.Available = append(report.Available, GuildType(item.ID).Label)
				}
			}
		}
		if e != nil {
			return report, e
		}
		if issue := confirmed.OutcomeError(); issue != nil {
			return report, issue
		}
	}
	return report, nil
}

type AnimalReport struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	FamilyID   string   `json:"family_id"`
	Inventory  []string `json:"inventory,omitempty"`
	Today      []string `json:"today,omitempty"`
	Enemy      []string `json:"enemy,omitempty"`
	Score      *int64   `json:"score"`
	EnemyScore *int64   `json:"enemy_score"`
	Note       string   `json:"note,omitempty"`
}

func TodayAnimal(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "animal")
	if err != nil {
		return nil, err
	}
	report := animalReport(s, data)
	if inventory, ok := data["animal"].(map[string]any); !ok {
		return nil, fmt.Errorf("未返回动物库存，字段类型 %T", data["animal"])
	} else if len(inventory) == 0 {
		report.Note = "当前动物库存为空"
	} else if len(report.Inventory) == 0 {
		return nil, fmt.Errorf("库存含 %d 个条目，未识别动物编号", len(inventory))
	}
	return report, nil
}

// The baseline belongs to this account. Never borrow counts from a different guild.
func animalReport(s runtime.Session, data map[string]any) AnimalReport {
	r := AnimalReport{ID: s.Account.ID, Name: s.Account.Name, FamilyID: s.Account.FamilyID}
	now, ok := data["animal"].(map[string]any)
	if !ok {
		r.Note = "未返回动物库存"
		return r
	}
	var start map[string]int64
	valid := json.Unmarshal([]byte(s.Account.InitAnimals), &start) == nil && start != nil
	var observed map[string]any
	observedOK := json.Unmarshal([]byte(s.Account.AllAnimals), &observed) == nil && len(observed) > 0
	counts := map[string]int64{}
	for key := range observed {
		if _, id, ok := strings.Cut(key, "itemId"); ok {
			counts[id]++
		}
	}
	var score, enemyScore int64
	var today, enemy []string
	weights := [...]int64{2, 2, 3, 3, 4, 6}
	for i, name := range []string{"浣熊", "企鹅", "野猪", "羊驼", "熊猫", "大象"} {
		id := strconv.Itoa(76 + i)
		weight := weights[i]
		n := reportNumber(now[id])
		if n == nil {
			if now[id] != nil || start[id] != 0 {
				valid = false
			}
			if counts[id] > 0 {
				observedOK = false
			}
			continue
		}
		r.Inventory = append(r.Inventory, fmt.Sprintf("%s %d", name, *n))
		delta := *n - start[id]
		if delta < 0 {
			valid = false
		}
		today = append(today, fmt.Sprintf("%s %d", name, delta))
		score += delta * weight
		remaining := counts[id] - delta
		if remaining < 0 {
			observedOK = false
		}
		enemy = append(enemy, fmt.Sprintf("%s %d", name, remaining))
		enemyScore += remaining * weight
	}
	if !valid || len(r.Inventory) == 0 {
		r.Note = "缺少有效初始记录，无法计算今日变化"
		return r
	}
	r.Today, r.Score = today, &score
	if observedOK {
		r.Enemy, r.EnemyScore = enemy, &enemyScore
	} else {
		r.Note = "动物记录不完整，无法估算对方得分"
	}
	return r
}

type GuildReport struct {
	EnergyReport
	Animals     AnimalReport `json:"animal_report"`
	EnemyName   string       `json:"enemy_name,omitempty"`
	EnemyID     string       `json:"enemy_id,omitempty"`
	FlushTimes  []string     `json:"flush_times,omitempty"`
	RankScores  []string     `json:"rank_scores,omitempty"`
	Laba        []string     `json:"laba,omitempty"`
	Unavailable []string     `json:"unavailable,omitempty"`
}

// FamilyReport takes a single account snapshot. Seasonal events can be absent.
func FamilyReport(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "animal", "dayDraw")
	if err != nil {
		return nil, err
	}
	r := GuildReport{EnergyReport: energyReport(ctx, s, data), Animals: animalReport(s, data)}
	if r.Energy == nil && len(r.Animals.Inventory) == 0 {
		return nil, fmt.Errorf("未返回公会汇总所需账号数据")
	}
	rob, err := call(ctx, s, "enterFamilyRob", nil)
	board, _ := rob["familyRob"].(map[string]any)
	if err != nil || board == nil {
		r.Unavailable = append(r.Unavailable, "动物看板")
	}
	for _, raw := range asList(board["myFlushTimeList"]) {
		if t := reportNumber(raw); t != nil {
			r.FlushTimes = append(r.FlushTimes, time.UnixMilli(*t).Format("15:04"))
		}
	}
	for _, raw := range asList(board["foodList"]) {
		food, _ := raw.(map[string]any)
		id := idString(food["familyId"])
		if food["familyId"] != nil && id != "" && id != "0" && id != r.FamilyID {
			r.EnemyID = id
			break
		}
	}
	if r.EnemyID != "" {
		info, e := islandCall(ctx, s, "searchFamily", url.Values{"id": {r.EnemyID}})
		enemy, _ := info["recommendFamilyInfo"].(map[string]any)
		name, _ := enemy["name"].(string)
		if e == nil && name != "" && (enemy["id"] == nil || idString(enemy["id"]) == r.EnemyID) {
			r.EnemyName = name
			if decoded, err := url.QueryUnescape(name); err == nil && strings.Contains(name, "%") {
				r.EnemyName = decoded
			}
		} else {
			r.Unavailable = append(r.Unavailable, "对方公会名称")
		}
	}
	ranks, err := call(ctx, s, "getMiningRankList", url.Values{"isAllRankList": {"1"}})
	list := asList(ranks["rankList"])
	if err != nil || len(list) == 0 {
		r.Unavailable = append(r.Unavailable, "挖矿排名")
	}
	for _, rank := range []int{500, 450, 400, 300, 200, 100} {
		if rank > len(list) {
			continue
		}
		item, _ := list[rank-1].(map[string]any)
		if n := reportNumber(item["score"]); n != nil {
			r.RankScores = append(r.RankScores, fmt.Sprintf("第%d名 %d", rank, *n))
		}
	}
	laba, err := call(ctx, s, "enterLabaBowl", url.Values{"fuid": {s.Account.ID}})
	bowl, _ := laba["labaBowl"].(map[string]any)
	if err != nil || bowl == nil {
		r.Unavailable = append(r.Unavailable, "腊八碗")
	}
	for _, raw := range asList(bowl["slotList"]) {
		slot, _ := raw.(map[string]any)
		if slot["fuid"] != nil || slot["itemId"] == nil || slot["rewardItemId"] == nil {
			continue
		}
		r.Laba = append(r.Laba, fmt.Sprintf("%s × %v → %s × %v", reportItem(slot["itemId"]), slot["itemCount"], reportItem(slot["rewardItemId"]), slot["rewardItemCount"]))
	}
	return r, ctx.Err()
}

func reportItem(raw any) string {
	names := map[string]string{"2": "能量", "17": "水果糖", "18": "拐棍糖", "19": "棒棒糖", "20": "蛋糕", "21": "姜饼男孩", "22": "姜饼女孩", "98": "芝麻", "99": "花生", "100": "抹茶", "101": "紫薯", "102": "草莓", "157": "苹果", "158": "香蕉", "159": "西瓜", "160": "草莓", "161": "樱桃", "184": "鱼叉", "185": "火箭鱼雷", "186": "球状水雷", "187": "挖矿层数"}
	id := idString(raw)
	if names[id] != "" {
		return names[id]
	}
	return "道具 " + id
}
