package feature

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type riceIngredient struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	PerSet  int    `json:"per_set"`
	Owned   int    `json:"owned"`
	InMail  int    `json:"in_mail"`
	Needed  int    `json:"needed"`
	Planned int    `json:"planned,omitempty"`
	Claimed int    `json:"claimed"`
	mails   []mailCandidate
}

type ricePlan struct {
	Ingredients []riceIngredient `json:"ingredients"`
	Sets        int              `json:"sets"`
	LimitingID  string           `json:"limiting_id"`
	Energy      any              `json:"energy"`
	MailEnergy  int64            `json:"mail_energy"`
	SummonStone any              `json:"summon_boss_stone"`
	Wheel       any              `json:"wheel_upgrade_174"`
}

// SearchRiceCake only reads inventory and mail. The legacy recipe uses one
// matching mail per ingredient and two each of sesame and peanut per set.
func SearchRiceCake(ctx context.Context, session runtime.Session) (any, error) {
	return planRice(ctx, session, 0)
}

func planRice(ctx context.Context, session runtime.Session, target int) (*ricePlan, error) {
	if err := requireZone(session); err != nil {
		return nil, err
	}
	state, err := session.Game.State(ctx, "riceCake")
	if err != nil {
		return nil, err
	}
	if err := riceCheck(state, "alive"); err != nil {
		return nil, err
	}
	stock, ok := state["riceCake"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("alive 未返回汤圆库存 riceCake，无法计算配方，未领取邮件")
	}
	mails, err := mailList(ctx, session)
	if err != nil {
		return nil, err
	}
	wheel, _ := state["wheelUpgradeItem"].(map[string]any)
	plan := &ricePlan{
		Energy: state["energy"], SummonStone: state["summonBossStone"], Wheel: wheel["174"],
		Ingredients: []riceIngredient{
			{ID: "98", Name: "芝麻", PerSet: 2},
			{ID: "99", Name: "花生", PerSet: 2},
			{ID: "100", Name: "抹茶", PerSet: 1},
			{ID: "101", Name: "紫薯", PerSet: 1},
			{ID: "102", Name: "草莓", PerSet: 1},
		},
	}
	for _, mail := range mails {
		candidate, err := candidateFor(mail)
		if err != nil {
			return nil, err
		}
		plan.MailEnergy += int64(candidate.energy)
		for i := range plan.Ingredients {
			ing := &plan.Ingredients[i]
			if mailMatches(mail, "煮汤圆成功开启", ing.ID) {
				ing.mails = append(ing.mails, candidate)
				break
			}
		}
	}
	for i := range plan.Ingredients {
		ing := &plan.Ingredients[i]
		if raw, ok := stock[ing.ID]; ok {
			n, err := exchangeCount(raw)
			if err != nil {
				return nil, fmt.Errorf("%s汤圆库存数量异常", ing.Name)
			}
			ing.Owned = n
		}
		ing.InMail = len(ing.mails)
		possible := (ing.Owned + ing.InMail) / ing.PerSet
		if i == 0 || possible < plan.Sets {
			plan.Sets, plan.LimitingID = possible, ing.ID
		}
	}
	if target > 0 {
		plan.Sets = min(target, plan.Sets)
	}
	for i := range plan.Ingredients {
		ing := &plan.Ingredients[i]
		ing.Needed = max(0, plan.Sets*ing.PerSet-ing.Owned)
	}
	return plan, nil
}

// MakeRiceCake matches the legacy button: claim just enough ingredients for
// the requested total set count. Exchanging the sets is a distinct action.
func MakeRiceCake(amount int, maxMails ...int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		p, err := planMail(ctx, s, "make-rice-cake", "", "", amount, maxMails)
		if err != nil {
			return nil, err
		}
		if err = p.claim(ctx, s); err != nil {
			return nil, err
		}
		return struct {
			*ricePlan
			Claimed   int  `json:"claimed"`
			Limited   bool `json:"limited"`
			Remaining int  `json:"remaining"`
		}{p.rice, len(p.selected), p.limited, p.needed - len(p.selected)}, nil
	}
}

func riceCall(ctx context.Context, session runtime.Session, cmd string, args url.Values) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := call(ctx, session, cmd, args)
	if err != nil {
		return nil, err
	}
	return body, riceCheck(body, cmd)
}

func riceCheck(data map[string]any, cmd string) error {
	if data == nil {
		return fmt.Errorf("%s 无响应数据", cmd)
	}
	if code := data["error"]; code != nil && idString(code) != "0" {
		n, err := strconv.Atoi(idString(code))
		if err != nil {
			return fmt.Errorf("%s 返回异常错误码", cmd)
		}
		return fmt.Errorf("%s 返回错误码 %d", cmd, n)
	}
	return nil
}

// AddFirewood returns a preview when no targets are given. Never infer
// recipients from the account directory or automatically open another box.
func AddFirewood(target, quality string) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		if err := requireZone(session); err != nil {
			return nil, err
		}
		targets := map[string]bool{}
		if strings.TrimSpace(target) != "" {
			for _, raw := range strings.Split(target, ",") {
				id := strings.TrimSpace(raw)
				n, err := strconv.ParseUint(id, 10, 64)
				if err != nil || n == 0 {
					return nil, fmt.Errorf("添柴目标必须是有效 UID")
				}
				targets[strconv.FormatUint(n, 10)] = true
			}
		}
		qualities := map[int]bool{}
		if quality == "" {
			quality = "0"
		}
		for _, raw := range strings.Split(quality, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || n < 0 || n > 3 {
				return nil, fmt.Errorf("汤圆品质应为 0、1、2 或 3")
			}
			qualities[n] = true
		}
		body, err := riceCall(ctx, session, "getSteamBoxHelpList", nil)
		if err != nil {
			return nil, err
		}
		help, ok := body["helpList"].([]any)
		if !ok {
			return nil, fmt.Errorf("未返回汤圆助力列表")
		}
		eligible, ready, added := []string{}, []string{}, []string{}
		now := time.Now().UnixMilli()
		for _, raw := range help {
			friend, _ := raw.(map[string]any)
			id := idString(friend["uid"])
			box, _ := friend["steamBox"].(map[string]any)
			start := int64(numberOf(box["startTime"]))
			wood, ok := box["firewood"].(float64)
			if !ok || wood < 0 || wood > 3 || start <= 0 || friend["uid"] == nil {
				continue
			}
			end := start + int64(1+2*(3-wood))*time.Hour.Milliseconds()
			if now >= end {
				ready = append(ready, id)
				continue
			}
			if wood == 3 || !(qualities[0] || qualities[int(numberOf(box["quality"]))]) {
				continue
			}
			eligible = append(eligible, id)
			if !targets[id] {
				continue
			}
			delete(targets, id)
			_, err = riceCall(ctx, session, "addFirewood", url.Values{"fuid": {id}})
			if err != nil {
				return nil, fmt.Errorf("已添柴 %d 次，给 %s 添柴失败：%w", len(added), id, err)
			}
			added = append(added, id)
		}
		return map[string]any{"eligible": eligible, "ready": ready, "added": added, "preview": strings.TrimSpace(target) == ""}, nil
	}
}
