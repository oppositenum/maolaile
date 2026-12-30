package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// SignOptions are scoped to one manual request. Scheduled runs never inherit
// a previous manual purchase or upgrade selection.
type SignOptions struct{ Upgrade, Shop bool }
type SignReceipt struct {
	pendingTiers int64
	DailyReceipt
	DailyChecked bool     `json:"daily_checked"`
	Signed       *bool    `json:"signed,omitempty"`
	Steps        int      `json:"steps"`
	PriorPrizes  []string `json:"prior_sign_prizes,omitempty"`
	Prizes       []string `json:"sign_prizes,omitempty"`
	Notes        []string `json:"sign_notes,omitempty"`
	Issues       []string `json:"sign_errors,omitempty"`
	GuildClaimed int      `json:"guild_claimed,omitempty"`
}

func (r SignReceipt) OutcomeError() error {
	if len(r.Issues) != 0 {
		return fmt.Errorf("签到有 %d 项异常：%s", len(r.Issues), r.Issues[0])
	}
	return r.DailyReceipt.OutcomeError()
}

func (r *SignReceipt) step(ctx context.Context, s runtime.Session, label, cmd string, args url.Values) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Steps++
	body, err := call(ctx, s, cmd, args)
	if err != nil {
		return nil, fmt.Errorf("%s：%w", label, err)
	}
	if body == nil {
		return nil, fmt.Errorf("%s 未收到回执", label)
	}
	if raw := body["error"]; raw != nil {
		code, e := strconv.Atoi(idString(raw))
		// getHelpItem can reject all four requests with 10010 while daily
		// and guild queries still work. Never treat this as a claimed item.
		if cmd == "getHelpItem" && e == nil && code == 10010 {
			r.Notes = append(r.Notes, label+" 未受理（10010），继续后续任务")
			return nil, nil
		}
		if e != nil || code < 0 || code >= 10000 {
			return nil, fmt.Errorf("%s 返回异常状态，已停止", label)
		}
		if cmd == "getFamilySignPrize" && code == 349 {
			if tier, err := strconv.Atoi(args.Get("id")); err == nil && tier >= 1 && tier <= 3 {
				r.pendingTiers |= 1 << (tier - 1)
			}
		}
		if code != 0 {
			r.Notes = append(r.Notes, fmt.Sprintf("%s 未受理（%d）", label, code))
			return nil, nil
		}
	}
	return body, nil
}

const signFlagKey = "familySignPrizeFlag"

// Each of the three low bits records a claimed tier. Do not treat a missing
// flag as zero: repeat responses can contain balances without any new items.
func signFlags(data map[string]any) (int64, bool) {
	value := reportNumber(data[signFlagKey])
	if value == nil || *value < 0 {
		return 0, false
	}
	return *value, true
}

func (r *SignReceipt) claimTiers(ctx context.Context, s runtime.Session) error {
	state, err := reportState(ctx, s, signFlagKey)
	if err != nil {
		return fmt.Errorf("查询公会签到奖励：%w", err)
	}
	flags, known := signFlags(state)
	for i := 1; i <= 3; i++ {
		tier := strconv.Itoa(i)
		bit := int64(1) << (i - 1)
		label := "公会签到第 " + tier + " 档"
		if known && flags&bit != 0 {
			r.PriorPrizes = append(r.PriorPrizes, tier+" 档")
			continue
		}
		body, err := r.step(ctx, s, label, "getFamilySignPrize", url.Values{"id": {tier}})
		if err != nil {
			return err
		}
		if body == nil {
			continue
		}
		items, _ := body["getItem"].(map[string]any)
		after, ok := signFlags(body)
		if !ok && len(items) == 0 {
			latest, e := reportState(ctx, s, signFlagKey)
			if e != nil {
				return fmt.Errorf("%s 复查失败：%w", label, e)
			}
			after, ok = signFlags(latest)
		}
		switch {
		case len(items) > 0:
			r.Prizes = append(r.Prizes, tier+" 档")
		case ok && after&bit != 0 && known:
			r.Prizes = append(r.Prizes, tier+" 档")
		case ok && after&bit != 0:
			r.Notes = append(r.Notes, label+"已领取，无法确定领取时间")
		case ok:
			r.Notes = append(r.Notes, label+"当前仍未领取")
		default:
			r.Issues = append(r.Issues, label+"未返回道具或领取标记")
		}
		if ok {
			flags = after
			known = true
		}
	}
	return nil
}

func SignRewards(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	r := SignReceipt{}
	if err := r.claimTiers(ctx, s); err != nil {
		r.Issues = append(r.Issues, err.Error())
	}
	return r, nil
}

// A batch finishes the guild sign-in phase for every selected member before
// checking the three guild milestones. A repeat sign-in may still have rewards.
func BeginSign(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	r := SignReceipt{}
	if _, err := r.step(ctx, s, "查看蒸箱", "enterSteamBox", url.Values{"fuid": {s.Account.ID}}); err != nil {
		return nil, err
	}
	body, err := r.step(ctx, s, "公会签到", "familySign", nil)
	if err != nil {
		return nil, err
	}
	signed := body != nil
	r.Signed = &signed
	return r, nil
}
func FamilySign(ctx context.Context, s runtime.Session) (any, error) {
	return SignOptions{}.Run(ctx, s)
}
func (o SignOptions) Run(ctx context.Context, s runtime.Session) (any, error) {
	start, err := BeginSign(ctx, s)
	if err != nil {
		return nil, err
	}
	return o.Finish(ctx, s, start.(SignReceipt))
}
func (o SignOptions) Finish(ctx context.Context, s runtime.Session, r SignReceipt) (any, error) {
	if err := r.followUp(ctx, s, o); err != nil {
		r.Issues = append(r.Issues, err.Error())
	}
	return r, nil
}

func (r *SignReceipt) followUp(ctx context.Context, s runtime.Session, o SignOptions) error {
	type step struct {
		label, cmd string
		args       url.Values
		share      bool
	}
	base := []step{
		{"个人签到", "sign", nil, false}, {"每日礼包", "getFreeDailyGiftBox", nil, false},
		{"幸运转盘", "playLuckyWheel", url.Values{"ad": {"1"}}, true},
		{"免费夹子", "getFreeClamp", nil, true}, {"邀请奖励", "getInviteSnow", nil, true},
		{"好友能量", "autoFriendEnergy", nil, false},
	}
	for _, v := range base {
		if err := pauseAction(ctx, time.Second); err != nil {
			return err
		}
		if v.share {
			if _, err := r.step(ctx, s, v.label+"分享", "addDayTaskShareCnt", nil); err != nil {
				return err
			}
			if _, err := r.step(ctx, s, v.label+"分享奖", "getSharePrize", url.Values{"noEnergy": {"1"}}); err != nil {
				return err
			}
		}
		if _, err := r.step(ctx, s, v.label, v.cmd, v.args); err != nil {
			return err
		}
	}
	for i := 1; i <= 6; i++ {
		if err := pauseAction(ctx, 200*time.Millisecond); err != nil {
			return err
		}
		if _, err := r.step(ctx, s, "能量分享", "addDayTaskShareCnt", nil); err != nil {
			return err
		}
		if _, err := r.step(ctx, s, "能量第 "+strconv.Itoa(i)+" 次", "getSharePrize", url.Values{"noEnergy": {"0"}}); err != nil {
			return err
		}
	}
	if err := r.claimTiers(ctx, s); err != nil {
		r.Issues = append(r.Issues, err.Error())
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if o.Upgrade {
		body, err := r.step(ctx, s, "升级转盘", "upgradeWheel", nil)
		if err != nil {
			return err
		}
		if body != nil {
			wheel, _ := body["wheelUpgradeItem"].(map[string]any)
			if wheel["flag"] != true {
				r.Notes = append(r.Notes, "转盘未确认升级")
			}
		}
	}
	if err := r.CollectHelp(ctx, s); err != nil {
		return err
	}
	if _, err := r.step(ctx, s, "公会聊天", "familyChat", url.Values{"content": {"Hi"}}); err != nil {
		return err
	}
	if _, err := r.step(ctx, s, "收矿金", "collectMineGold", nil); err != nil {
		return err
	}
	if o.Shop {
		if _, err := r.step(ctx, s, "公会商店", "familyShop", url.Values{"id": {"1"}}); err != nil {
			return err
		}
	}
	return r.collectTasks(ctx, s, true)
}

// RewardSweep follows the four legacy online-check reward windows without
// sending chat, signing in again, opening gift boxes or changing companions.
func RewardSweep(ctx context.Context, s runtime.Session) (any, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	r := SignReceipt{}
	if s.Account.FamilyID != "" && s.Account.FamilyID != "0" {
		if err := r.claimTiers(ctx, s); err != nil {
			r.Issues = append(r.Issues, err.Error())
		}
	}
	if err := r.collectTasks(ctx, s, false); err != nil {
		r.Issues = append(r.Issues, err.Error())
	}
	return r, nil
}

func (r *SignReceipt) collectTasks(ctx context.Context, s runtime.Session, withGifts bool) error {
	daily, err := dailyAwards(ctx, s, true, withGifts)
	r.DailyReceipt = daily
	r.DailyChecked = err == nil
	if err != nil {
		return fmt.Errorf("每日任务：%w", err)
	}
	if s.Account.FamilyID == "" || s.Account.FamilyID == "0" {
		return nil
	}
	report, err := ClaimFamilyDayTask(ctx, s)
	if err != nil {
		return fmt.Errorf("公会任务：%w", err)
	}
	r.GuildClaimed = report.(TaskReport).Claimed
	return nil
}

// CollectHelp follows the legacy wave and three shovel requests. A rejected
// activity reward is independent of the remaining sign-in tasks.
func (r *SignReceipt) CollectHelp(ctx context.Context, s runtime.Session) error {
	for i := -1; i < 3; i++ {
		if i == 0 {
			if err := pauseAction(ctx, time.Second); err != nil {
				return err
			}
		}
		label, args := "海浪", url.Values{"type": {"0"}}
		if i >= 0 {
			label = "铲子 " + strconv.Itoa(i+1)
			args = url.Values{"type": {"1"}, "index": {strconv.Itoa(i)}}
		}
		if _, err := r.step(ctx, s, label, "getHelpItem", args); err != nil {
			return err
		}
	}
	return nil
}

// GuildSignStatus checks individual attendance independently of milestone rewards.
func GuildSignStatus(ctx context.Context, s runtime.Session) (any, error) {
	data, err := reportState(ctx, s, "isFamilySign", "familyId", "uid")
	if err != nil {
		return nil, err
	}
	family := idString(data["familyId"])
	if family == "" || family == "0" || family != s.Account.FamilyID {
		return nil, fmt.Errorf("未加入公会或公会已变更，请刷新")
	}
	flag := idString(data["isFamilySign"])
	if flag != "0" && flag != "1" {
		return nil, fmt.Errorf("未返回有效公会签到状态")
	}
	if idString(data["uid"]) != s.Account.ID {
		return nil, fmt.Errorf("游戏账号身份未确认")
	}
	result := map[string]any{"family_id": family, "guild_signed": flag == "1", "nickname": s.Account.Name}
	f, e := animalFamily(ctx, s)
	if e == nil && idString(f["id"]) == family {
		if n := reportNumber(f["signCount"]); n != nil && *n >= 0 {
			result["sign_count"] = *n
			result["members"] = len(asList(f["memberList"]))
		}
	}
	return result, nil
}
