package feature

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// DailyOptions applies only to a full daily run. Sign-in and claim-only
// actions must never inherit its spending or gifting permissions.
type DailyOptions struct {
	DrawLimit   int
	Pets        bool
	Gift        bool
	BuildFamily string
	IsManaged   func(string) bool
}

type DailyRunReceipt struct {
	DailyReceipt
	GuildClaimed int      `json:"guild_claimed"`
	Drawn        int      `json:"drawn"`
	Attacks      int      `json:"attacks"`
	Steals       int      `json:"steals"`
	Notes        []string `json:"notes,omitempty"`
}

// A single draw/attack/steal may count towards multiple slots. Use the
// greatest outstanding requirement in each group, independently of map order.
type dailyGoals struct {
	draws, attacks, steals, hearts int
	feed, mine, gift               bool
}

func dailyRequirements(tasks map[string]any) (dailyGoals, error) {
	var g dailyGoals
	for _, slot := range slices.Sorted(maps.Keys(tasks)) {
		task, err := parseDailySlot(slot, tasks[slot])
		if err != nil {
			return g, err
		}
		id := task.id
		remaining := int(objectives[id].minimum - task.done)
		if task.claimed || remaining <= 0 {
			continue
		}
		switch id {
		case "3", "4":
			g.draws = max(g.draws, remaining)
		case "5", "6":
			g.attacks = max(g.attacks, remaining)
		case "7", "8":
			g.steals = max(g.steals, remaining)
		case "13":
			g.feed = true
		case "14", "15":
			g.hearts = max(g.hearts, remaining)
		case "16":
			g.mine = true
		case "23":
			g.gift = true
		}
	}
	return g, nil
}

func (o DailyOptions) Run(ctx context.Context, s runtime.Session) (any, error) {
	var r DailyRunReceipt
	if err := requireZone(s); err != nil {
		return r, err
	}
	if o.DrawLimit < 0 || o.DrawLimit > 100 || (o.Gift && o.IsManaged == nil) {
		return r, fmt.Errorf("每日任务转盘上限应为 0 至 100，赠送需指定账号范围")
	}
	if err := r.gifts(ctx, s); err != nil {
		return r, err
	}
	tasks, err := dailyTasks(ctx, s)
	if err != nil {
		return r, err
	}
	g, err := dailyRequirements(tasks)
	if err != nil {
		return r, err
	}
	if err = o.prepare(ctx, s, g, &r); err != nil {
		return r, err
	}

	// Legacy order: personal awards and second gift pass, then guild
	// awards and shield preparation, then the outstanding draw objectives.
	claimed, err := runDaily(ctx, s, true)
	claimed.Gifts = append(r.Gifts, claimed.Gifts...)
	r.DailyReceipt = claimed
	if err != nil || len(claimed.Errors) > 0 {
		return r, err
	}
	r.Reason = ""
	if s.Account.FamilyID != "" && s.Account.FamilyID != "0" {
		value, err := ClaimFamilyDayTask(ctx, s)
		if err != nil {
			return r, err
		}
		report := value.(TaskReport)
		r.GuildClaimed = report.Claimed
		if o.BuildFamily == s.Account.FamilyID && slices.Contains(report.Pending, "护盾防御住1次攻击") {
			state, err := reportState(ctx, s, "star")
			if err != nil {
				return r, err
			}
			star := reportNumber(state["star"])
			if star == nil || *star < 0 {
				return r, fmt.Errorf("未返回有效星星数量")
			}
			if *star%10 != 1 && *star%10 != 6 {
				if _, err := islandCall(ctx, s, "buildUp", url.Values{"id": {"1"}}); err != nil {
					return r, err
				}
				r.Notes = append(r.Notes, "护盾任务已提交 1 号建筑升级")
			}
		}
	}
	if err = r.drawDaily(ctx, s, g, o.DrawLimit); err != nil {
		return r, err
	}
	if r.Drawn > 0 {
		// Claim newly unlocked personal tasks without repeating the gift steps.
		after, err := dailyAwards(ctx, s, true, false)
		r.Claimed += after.Claimed
		if err != nil {
			return r, err
		}
		r.Pending, r.Available = after.Pending, after.Available
		r.Errors = append(r.Errors, after.Errors...)
	}
	return r, nil
}

func (o DailyOptions) prepare(ctx context.Context, s runtime.Session, g dailyGoals, r *DailyRunReceipt) error {
	if o.Pets && g.feed {
		if _, err := r.tryDaily(ctx, s, "喂宠物", "companionActive", "id", []string{"3", "2", "1", "4"}, nil); err != nil {
			return err
		}
	}
	if o.Pets {
		for range g.hearts {
			ok, err := r.tryDaily(ctx, s, "使用爱心", "useCompanionWine", "count", []string{"1", "2", "3", "4"}, nil)
			if err != nil {
				return err
			}
			if !ok {
				break
			}
		}
	}
	if g.mine {
		if _, err := islandCall(ctx, s, "collectMineGold", nil); err != nil {
			return err
		}
		r.Notes = append(r.Notes, "已提交收取存钱罐")
	}
	if !o.Gift || !g.gift {
		return nil
	}
	body, err := islandCall(ctx, s, "getPieceList", nil)
	if err != nil {
		return err
	}
	pieces, ok := body["pieceList"].(map[string]any)
	if !ok {
		return fmt.Errorf("未返回拼图列表")
	}
	for n := 1; n <= 9; n++ {
		id := strconv.Itoa(n)
		piece, _ := pieces[id].(map[string]any)
		count := reportNumber(piece["count"])
		if count == nil || *count <= 0 {
			continue
		}
		friends, err := rankList(ctx, s, "friendsRank", "friends", nil)
		if err != nil {
			return err
		}
		var targets []string
		for _, friend := range friends {
			row, _ := friend.(map[string]any)
			uid := idString(row["uid"])
			if uid != "" && uid != s.Account.ID && o.IsManaged(uid) && !slices.Contains(targets, uid) {
				targets = append(targets, uid)
			}
		}
		if len(targets) == 0 {
			r.Notes = append(r.Notes, "没有本主号名下可接收拼图的好友")
			return nil
		}
		_, err = r.tryDaily(ctx, s, "赠送拼图 "+id, "giftPiece", "targetUid", targets, url.Values{"id": {id}})
		return err
	}
	r.Notes = append(r.Notes, "没有可赠送的普通拼图")
	return nil
}

// Only an explicit game rejection permits trying a different candidate.
// Transport failures and invalid replies must not cause another spend.
func (r *DailyRunReceipt) tryDaily(ctx context.Context, s runtime.Session, label, cmd, key string, values []string, args url.Values) (bool, error) {
	if args == nil {
		args = make(url.Values)
	}
	var last error
	for _, value := range values {
		args.Set(key, value)
		body, err := islandCall(ctx, s, cmd, args)
		if err == nil {
			r.Notes = append(r.Notes, label+" 已受理（"+value+"）")
			return true, nil
		}
		code := reportNumber(body["error"])
		if code == nil || *code <= 0 || *code >= 10000 {
			return false, err
		}
		last = err
	}
	r.Notes = append(r.Notes, fmt.Sprintf("%s 未受理，%v", label, last))
	return false, nil
}

func (r *DailyRunReceipt) drawDaily(ctx context.Context, s runtime.Session, g dailyGoals, limit int) error {
	optional := optionalGameCall(ctx, s, &r.Notes)
	for r.Drawn < g.draws || r.Attacks < g.attacks || r.Steals < g.steals {
		if r.Drawn >= limit {
			r.Notes = append(r.Notes, fmt.Sprintf("转盘上限 %d，剩余摇 %d、攻击 %d、偷取 %d", limit, max(0, g.draws-r.Drawn), max(0, g.attacks-r.Attacks), max(0, g.steals-r.Steals)))
			break
		}
		if r.Drawn > 0 {
			if err := islandPause(ctx, 2100*time.Millisecond); err != nil {
				return err
			}
		}
		body, err := islandCall(ctx, s, "draw", url.Values{"drawMulti": {"1"}})
		if err != nil {
			return fmt.Errorf("已摇 %d 次：%w", r.Drawn, err)
		}
		id, err := strconv.Atoi(idString(body["id"]))
		if err != nil || id <= 0 {
			return fmt.Errorf("已摇 %d 次，本次转盘回执不明确", r.Drawn)
		}
		r.Drawn++
		if id == 3 || id == 10 {
			if _, err := resolveDrawEvent(ctx, s, id, body, false); err != nil {
				return fmt.Errorf("已摇 %d 次，请核对转盘事件：%w", r.Drawn, err)
			}
			if id == 3 {
				r.Attacks++
			} else {
				r.Steals++
			}
		}
		if err := claimDrawBonuses(ctx, body, optional); err != nil {
			return fmt.Errorf("已摇 %d 次，转盘附加奖励：%w", r.Drawn, err)
		}
		if energy := reportNumber(body["energy"]); energy != nil && *energy == 0 {
			r.Notes = append(r.Notes, "能量已用完")
			break
		}
	}
	return nil
}
