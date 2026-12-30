package feature

import (
	"context"
	"fmt"

	"net/url"
	"strings"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// mailCandidate never leaves the worker. Preview and execution use identical
// selection logic without transmitting any mail identifier to the browser.
type mailCandidate struct {
	id         string
	energy     int
	ingredient *riceIngredient
}

type mailPlan struct {
	kind      string
	matched   int
	needed    int
	estimated int
	selected  []mailCandidate
	limited   bool
	rice      *ricePlan
}

func (p *mailPlan) summary() map[string]any {
	remaining := p.needed - len(p.selected)
	if p.kind == "claim-energy-mail" {
		remaining = p.needed - p.estimated
	}
	result := map[string]any{"kind": p.kind, "matched": p.matched, "planned": len(p.selected), "estimated_energy": p.estimated, "needed": p.needed, "remaining": max(0, remaining), "limited": p.limited}
	if p.rice != nil {
		result["sets"] = p.rice.Sets
	}
	return result
}

// MailPreview lists only aggregates. It never invokes an attachment or
// read-status command. A later claim reloads the inbox and honours its cap.
func MailPreview(kind, title, itemType string, amount int, maxMails ...int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		plan, err := planMail(ctx, s, kind, title, itemType, amount, maxMails)
		if err != nil {
			return nil, err
		}
		out := plan.summary()
		out["preview"] = true
		if len(maxMails) == 1 {
			out["max_mails"] = maxMails[0]
		}
		if plan.limited {
			out["planned"] = 0
			out["estimated_energy"] = 0
			out["remaining"] = plan.needed
			out["reason"] = "超过本次上限，实际操作将拒绝领取"
		}
		return out, nil
	}
}

func planMail(ctx context.Context, s runtime.Session, kind, title, itemType string, amount int, limits []int) (*mailPlan, error) {
	if err := requireZone(s); err != nil {
		return nil, err
	}
	if amount <= 0 {
		return nil, fmt.Errorf("领取目标必须为正整数")
	}
	if len(limits) > 1 || len(limits) == 1 && limits[0] <= 0 {
		return nil, fmt.Errorf("max_mails 必须是正整数")
	}
	limit := 1
	if len(limits) == 1 {
		limit = limits[0]
	}
	p := &mailPlan{kind: kind, needed: amount}
	switch kind {
	case "make-rice-cake":
		rice, err := planRice(ctx, s, amount)
		if err != nil {
			return nil, err
		}
		p.rice = rice
		p.needed = 0
		for i := range rice.Ingredients {
			ing := &rice.Ingredients[i]
			p.matched += ing.InMail
			p.needed += ing.Needed
			for _, candidate := range ing.mails[:ing.Needed] {
				candidate.ingredient = ing
				p.add(candidate, limit)
			}
			// A cap can leave a partially funded set. Report only sets the
			// selected messages could complete, not those in the entire inbox.
			rice.Sets = min(rice.Sets, (ing.Owned+ing.Planned)/ing.PerSet)
		}
		return p, nil
	case "claim-energy-mail":
		gap, err := energyGap(ctx, s, amount)
		if err != nil {
			return nil, err
		}
		p.needed = gap
		itemType = "2"
	case "claim-mail":
		if strings.TrimSpace(title) == "" && strings.TrimSpace(itemType) == "" {
			return nil, fmt.Errorf("请指定邮件标题或附件类型")
		}
	default:
		return nil, fmt.Errorf("不支持的邮件操作")
	}
	title, itemType = mailFilter(strings.TrimSpace(title), strings.TrimSpace(itemType))
	mails, err := mailList(ctx, s)
	if err != nil {
		return nil, err
	}
	for _, mail := range mails {
		if !mailMatches(mail, title, itemType) {
			continue
		}
		candidate, err := candidateFor(mail)
		if err != nil {
			return nil, err
		}
		if kind == "claim-energy-mail" && candidate.energy == 0 {
			continue
		}
		p.matched++
		if kind == "claim-energy-mail" {
			if p.estimated >= p.needed {
				continue
			}
		} else if len(p.selected) >= amount {
			continue
		}
		p.add(candidate, limit)
	}
	return p, nil
}

func (p *mailPlan) add(candidate mailCandidate, limit int) {
	if len(p.selected) >= limit {
		p.limited = true
		return
	}
	if candidate.ingredient != nil {
		candidate.ingredient.Planned++
	}
	p.selected = append(p.selected, candidate)
	p.estimated += candidate.energy
}

func mailList(ctx context.Context, s runtime.Session) ([]map[string]any, error) {
	body, err := islandCall(ctx, s, "getMailList", nil)
	if err != nil {
		return nil, err
	}
	raw, ok := body["mailList"].([]any)
	if !ok {
		return nil, fmt.Errorf("未返回邮件列表")
	}
	seen := map[string]bool{}
	list := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		mail, _ := item.(map[string]any)
		id, ok := mail["mailid"].(string)
		if !ok || strings.TrimSpace(id) == "" || seen[id] {
			continue
		}
		seen[id] = true
		list = append(list, mail)
	}
	return list, nil
}

func candidateFor(mail map[string]any) (mailCandidate, error) {
	id, _ := mail["mailid"].(string)
	candidate := mailCandidate{id: id}
	for _, raw := range asList(mail["attachments"]) {
		attachment, _ := raw.(map[string]any)
		if idString(attachment["type"]) != "2" {
			continue
		}
		params := asList(attachment["params"])
		if len(params) == 0 {
			return mailCandidate{}, fmt.Errorf("邮件能量附件缺少数量")
		}
		for _, value := range params {
			n, err := exchangeCount(value)
			if err != nil {
				return mailCandidate{}, fmt.Errorf("邮件能量附件数量异常")
			}
			candidate.energy += n
		}
	}
	return candidate, nil
}

// Give each selected message exactly one claim attempt. Never substitute
// another message after a rejection or an ambiguous receipt.
func (p *mailPlan) claim(ctx context.Context, s runtime.Session) error {
	if p.limited {
		return fmt.Errorf("需要领取的邮件超过本次上限，未领取任何邮件")
	}
	for i, candidate := range p.selected {
		args := url.Values{"mailid": {candidate.id}}
		got, err := islandCall(ctx, s, "getMailAttachments", args)
		if err != nil {
			return fmt.Errorf("已确认领取 %d 封，下一封领取失败：%w", i, err)
		}
		if id, ok := got["mailid"].(string); !ok || id != candidate.id {
			return fmt.Errorf("已确认领取 %d 封，下一封回执不符，已停止", i)
		}
		if candidate.ingredient != nil {
			candidate.ingredient.Claimed++
		}
		read, err := islandCall(ctx, s, "readMail", args)
		if err != nil {
			return fmt.Errorf("已确认领取 %d 封，设置已读失败：%w", i+1, err)
		}
		if id, ok := read["mailid"]; ok && id != candidate.id {
			return fmt.Errorf("已确认领取 %d 封，已读回执不符，已停止", i+1)
		}
	}
	return nil
}

func ClaimMail(ctx context.Context, s runtime.Session, title, itemType string, amount int, maxMails ...int) (any, error) {
	p, err := planMail(ctx, s, "claim-mail", title, itemType, amount, maxMails)
	if err != nil {
		return nil, err
	}
	if err = p.claim(ctx, s); err != nil {
		return nil, err
	}
	result := p.summary()
	result["claimed"] = len(p.selected)
	result["attempts"] = len(p.selected)
	return result, nil
}

// ClaimMiningRewards claims mining score rewards until the server stops returning an item.
func ClaimMiningRewards(ctx context.Context, session runtime.Session) (any, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	claimed := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := call(ctx, session, "getMiningScoreReward", nil)
		if err != nil {
			return nil, err
		}
		item, _ := body["getItem"].(map[string]any)
		if len(item) == 0 {
			break
		}
		claimed++
	}
	return map[string]any{"claimed": claimed}, nil
}

func mailFilter(title, itemType string) (string, string) {
	switch title {
	case "煮汤圆成功开启(芝麻)":
		return "煮汤圆成功开启", "98"
	case "煮汤圆成功开启(花生)":
		return "煮汤圆成功开启", "99"
	case "煮汤圆成功开启(抹茶)":
		return "煮汤圆成功开启", "100"
	case "煮汤圆成功开启(紫薯)":
		return "煮汤圆成功开启", "101"
	case "煮汤圆成功开启(草莓)":
		return "煮汤圆成功开启", "102"
	case "邮件能量":
		return "", "2"
	default:
		return title, itemType
	}
}

func mailMatches(mail map[string]any, title, itemType string) bool {
	gotTitle, _ := mail["title"].(string)
	if title != "" && gotTitle != title {
		return false
	}
	if itemType == "" {
		return true
	}
	for _, item := range asList(mail["attachments"]) {
		attachment, _ := item.(map[string]any)
		if attachment != nil && idString(attachment["type"]) == itemType {
			return true
		}
	}
	return false
}
