package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type GuildObjective struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Goal      int64  `json:"goal"`
	How       string `json:"how"`
	Available bool   `json:"available"`
}

var GuildCatalog = []GuildObjective{
	{"1", "护盾防御住1次攻击", 1, "在活动公会按星数尝试建造 1 号建筑一次，消耗金币。需要被攻击后成功防御。", true},
	{"2", "领取1次免费20能量", 1, "在游戏开放时段领取一次免费能量。", true},
	{"3", "在公会聊天发言1次", 1, "向本号当前公会发送一条 Hi，公会成员可见。", true},
	{"4", "领取1点好友赠送能量", 1, "收取好友已赠送的能量，需要有可收取的赠送。", true},
	{"5", "使用转盘100次", 100, "先利用已有转盘进度，差额可用一倍转盘补做，消耗能量。", true},
	{"6", "攻击仇人1次", 1, "额外转盘遇到攻击时优先选择仇人，可能攻击其他玩家。", true},
	{"7", "通过转盘获得3个护盾", 3, "额外转盘随机获得护盾，不能保证达标。", true},
	{"8", "偷对土豪2次", 2, "额外转盘遇到偷取时优先选土豪，可能偷取其他玩家金币。", true},
	{"9", "自己召唤的恶龙被击杀", 1, "对已有的龙尝试发射一枚普通炮弹，不召唤新龙，需最终击杀。", true},
	{"11", "使用魔法药水重置糖果树", 1, "糖果树活动时消耗药水刷新一次，原树会改变。", true},
	{"12", "使用时光机重置小岛", 1, "小岛寻宝期间刷新一次本人小岛，可能消耗时光机并改变现有布局。", true},
	{"13", "在糖果树上打出1个糖果", 1, "糖果树活动时向自己的树发射一次，可能消耗炮弹。", true},
	{"14", "在小岛寻宝中夹到1个宝石", 1, "小岛寻宝期间对自己小岛尝试一次，可能消耗夹子。", true},
	{"15", "分享3次", 3, "按剩余次数提交游戏内分享计数，最多 3 次。", true},
}

func GuildType(id string) GuildObjective {
	for _, v := range GuildCatalog {
		if v.ID == id {
			return v
		}
	}
	return GuildObjective{ID: id, Label: "未知任务 " + id}
}

type GuildItem struct {
	ID      string `json:"id"`
	Count   int64  `json:"count"`
	Claimed bool   `json:"claimed"`
}

func (i GuildItem) ready() bool {
	g := GuildType(i.ID)
	return !i.Claimed && g.Goal > 0 && i.Count >= g.Goal
}

type GuildProgress struct {
	Progress int64       `json:"progress"`
	Items    []GuildItem `json:"items"`
	Notes    []string    `json:"notes,omitempty"`
	Issues   []string    `json:"issues,omitempty"`
	Claimed  int         `json:"claimed"`
}

func (r GuildProgress) LogDetail() string {
	pending := 0
	for _, item := range r.Items {
		if !item.Claimed && !item.ready() {
			pending++
		}
	}
	return strings.Join(append([]string{fmt.Sprintf("转盘 %d 点，本次公会已领 %d 项，未完成 %d 项", r.Progress, r.Claimed, pending)}, r.Notes...), " · ")
}

func (r GuildProgress) OutcomeError() error {
	if len(r.Issues) > 0 {
		return fmt.Errorf("公会日常：%s", r.Issues[0])
	}
	return nil
}
func ReadGuildProgress(ctx context.Context, s runtime.Session) (GuildProgress, error) {
	var r GuildProgress
	if s.Account.FamilyID == "" || s.Account.FamilyID == "0" {
		return r, fmt.Errorf("未加入公会")
	}
	data, err := reportState(ctx, s, "dayDraw", "familyDayTask")
	if err != nil {
		return r, err
	}
	if id := idString(data["familyId"]); id != "" && id != s.Account.FamilyID {
		return r, fmt.Errorf("公会已变化，请刷新账号")
	}
	draw := reportNumber(data["dayDraw"])
	tasks, ok := data["familyDayTask"].(map[string]any)
	if draw == nil || *draw < 0 || !ok {
		return r, fmt.Errorf("未返回当天转盘进度或公会任务")
	}
	r.Progress = *draw
	r.Items = []GuildItem{}
	for id, v := range tasks {
		t, _ := v.(map[string]any)
		n, p := reportNumber(t["count"]), reportNumber(t["prize"])
		if n == nil || p == nil || *n < 0 || *p < 0 {
			return r, fmt.Errorf("公会任务 %s 进度不完整", id)
		}
		r.Items = append(r.Items, GuildItem{id, *n, *p > 0})
	}
	slices.SortFunc(r.Items, func(a, b GuildItem) int { x, _ := strconv.Atoi(a.ID); y, _ := strconv.Atoi(b.ID); return x - y })
	return r, nil
}

type GuildPlan struct {
	Threshold int64    `json:"threshold"`
	Spins     int      `json:"spins"`
	Types     []string `json:"types"`
	ClaimOnly string   `json:"-"` // Optional focus for the pre-window energy check.
}

// Reserve journals each spend before dispatch. A missing reply must never
// cause another spend on a later scan or after a server restart.
func RunGuildPlan(ctx context.Context, s runtime.Session, plan GuildPlan, settings map[string]string, reserve func(string) (bool, error)) (GuildProgress, error) {
	r, err := ReadGuildProgress(ctx, s)
	if err != nil {
		return r, err
	}
	if r.Progress < plan.Threshold {
		r.Notes = append(r.Notes, fmt.Sprintf("当天转盘 %d/%d，等待达标", r.Progress, plan.Threshold))
		return r, nil
	}
	selected := func(id string) bool { return slices.Contains(plan.Types, id) }
	spin, attack, steal := false, false, false
	limit := 0
	for _, i := range r.Items {
		if !selected(i.ID) || i.Claimed || i.ready() {
			continue
		}
		kind := GuildType(i.ID)
		if !kind.Available {
			continue
		}
		switch i.ID {
		case "5", "6", "7", "8":
			spin = true
			attack = attack || i.ID == "6"
			steal = steal || i.ID == "8"
			if i.ID == "5" {
				limit = max(limit, min(plan.Spins, int(kind.Goal-i.Count)))
			} else {
				limit = plan.Spins
			}
			continue
		case "1":
			if settings["active_family_id"] != s.Account.FamilyID {
				r.Notes = append(r.Notes, "非活动公会，跳过建造")
				continue
			}
		case "11", "13":
			if settings["active_name2"] != "糖果树" {
				r.Notes = append(r.Notes, "糖果树未配置，跳过")
				continue
			}
		case "12", "14":
			if settings["active_name2"] != "小岛寻宝" {
				r.Notes = append(r.Notes, "小岛寻宝未配置，跳过")
				continue
			}
		}
		// No stock or no target does not consume the day's attempt.
		reserveOnce := sync.OnceValues(func() (bool, error) { return reserve(i.ID) })
		attempts := 1
		if i.ID == "15" {
			attempts = int(kind.Goal - i.Count)
		}
		for range attempts {
			note, e := DoGuildObjective(ctx, s, i.ID, reserveOnce)
			if e != nil {
				r.Issues = append(r.Issues, kind.Label+"："+e.Error())
				break
			}
			if note == "" {
				break
			}
			r.Notes = append(r.Notes, note)
		}
	}
	if spin && limit > 0 {
		ok, e := reserve("spins")
		if e != nil {
			return r, e
		}
		if ok {
			note, e := DoGuildSpins(ctx, s, attack, steal, limit, plan.Types)
			if e != nil {
				r.Issues = append(r.Issues, e.Error())
			} else {
				r.Notes = append(r.Notes, note)
			}
		}
	}
	latest, e := ReadGuildProgress(ctx, s)
	if e != nil {
		return r, e
	}
	r.Progress, r.Items = latest.Progress, latest.Items
	return claimGuildMatching(ctx, s, r, plan.ClaimOnly)
}

func claimGuildReady(ctx context.Context, s runtime.Session, r GuildProgress) (GuildProgress, error) {
	return claimGuildMatching(ctx, s, r, "")
}

func claimGuildMatching(ctx context.Context, s runtime.Session, r GuildProgress, only string) (GuildProgress, error) {
	submitted := map[string]bool{}
	for _, i := range r.Items {
		if !i.ready() || (only != "" && i.ID != only) {
			continue
		}
		reply, e := call(ctx, s, "getFamilyDayTaskPrize", url.Values{"id": {i.ID}})
		if e != nil || len(reply) == 0 {
			r.Issues = append(r.Issues, "领取回执不明，停止后续领取")
			break
		}
		if e = islandError(GuildType(i.ID).Label, reply); e != nil {
			r.Issues = append(r.Issues, e.Error())
			continue
		}
		submitted[i.ID] = true
	}
	if len(submitted) > 0 {
		latest, e := ReadGuildProgress(ctx, s)
		if e != nil {
			return r, e
		}
		r.Items = latest.Items
		for _, i := range r.Items {
			if submitted[i.ID] && i.Claimed {
				r.Claimed++
				delete(submitted, i.ID)
			}
		}
		for id := range submitted {
			r.Issues = append(r.Issues, GuildType(id).Label+" 未确认到账")
		}
	}
	return r, nil
}
