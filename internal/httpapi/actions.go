package httpapi

import (
	"context"
	"fmt"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"net/http"
	"strconv"
)

func (s *Server) actionByName(name string, r *http.Request) (runtime.Action, bool) {
	for _, key := range []string{"draw_limit", "max_mails", "amount", "quantity", "target_score", "index", "piece", "stock", "star", "drawMulti", "share_type"} {
		if raw := r.URL.Query().Get(key); raw != "" {
			if _, err := strconv.Atoi(raw); err != nil {
				return func(context.Context, runtime.Session) (any, error) { return nil, fmt.Errorf("%s 必须是整数", key) }, true
			}
		}
	}
	q := r.URL.Query()
	mailCap := 1
	if q.Has("max_mails") {
		mailCap = queryInt(r, "max_mails")
	}
	switch name {
	case "scheduled-tasks":
		return s.scheduledTasks, true
	case "claim-return-gift":
		return feature.ClaimReturnGift, true
	case "event-status":
		return feature.EventStatus, true
	case "boss-status":
		return feature.BossStatus, true
	case "mail-preview":
		return feature.MailPreview(q.Get("kind"), q.Get("title"), q.Get("type"), queryInt(r, "amount"), mailCap), true
	case "user-info":
		return feature.GetUserInfo, true
	case "update-user-data":
		return feature.UpdateUserData, true
	case "friend-boss-cannon":
		return feature.ListFriendBossCannon(s.dir.Cannons), true
	case "enemy":
		return feature.Enemy(r.URL.Query().Get("isFriend")), true
	case "police-enemy":
		return feature.PoliceEnemy(r.URL.Query().Get("target"), r.URL.Query().Get("confirmed") == "1", r.URL.Query().Get("follow_draw") == "1"), true
	case "help-world-beach":
		return feature.HelpWorldBeach, true
	case "exchange-daily":
		return s.exchange(false), true
	case "exchange-last":
		return s.exchange(true), true
	case "exchange-rice-energy":
		return feature.ExchangeRiceEnergy(queryInt(r, "target")), true
	case "exchange-all-events":
		return feature.ExchangeAllEvents, true
	case "check-online":
		return feature.CheckOnline, true
	case "mining-status":
		return feature.MiningStatus, true
	case "beach-status":
		return feature.BeachStatus, true
	case "mail-status":
		return feature.MailStatus, true
	case "gift-piece":
		return feature.GiftPiece(r.URL.Query().Get("target"), queryInt(r, "piece"), queryInt(r, "amount")), true
	case "piece-status":
		return feature.DoneUserPiece, true
	case "exchange-xmas":
		return feature.ExchangeXmas(queryInt(r, "target")), true
	case "claim-energy-mail":
		return feature.GetMailPrizeWithEnergy(q.Get("title"), queryInt(r, "amount"), mailCap), true
	case "single-boss-attack":
		return feature.SingleBossAttack, true
	case "attack-help-boss-now":
		return feature.AttackHelpBoss, true
	case "guild-daily-status":
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.ReadGuildProgress(ctx, session)
		}, true
	case "draw-reward-status":
		return feature.DrawRewardAction(false), true
	case "draw-rewards":
		return feature.DrawRewardAction(true), true
	case "draw":
		multi := queryInt(r, "drawMulti")
		if r.URL.Query().Get("drawMulti") == "" {
			multi = 5
		}
		opts := feature.DrawOptions{UpgradePets: q.Get("upgrade_pets") == "1", HelpBox: q.Get("help_box") == "1"}
		return s.afterDraw(opts.Draw(queryInt(r, "amount"), multi, queryInt(r, "stock"), q.Get("mode"), q.Get("auto_events") == "1")), true
	case "family-energy":
		families, readErr := s.dir.Families(r.Context())
		limits := map[string]int{}
		for _, f := range families {
			n, _ := strconv.Atoi(f.Draw)
			// Families returns the legacy display adjustment, including 5 for raw zero.
			if n > 5 {
				limits[f.ID] = n
			}
		}
		return func(ctx context.Context, session runtime.Session) (any, error) {
			if readErr != nil {
				return nil, fmt.Errorf("无法读取公会日摇设置")
			}
			v, err := feature.FamilyEnergy(ctx, session)
			if err != nil {
				return nil, err
			}
			report := v.(feature.EnergyReport)
			n := limits[session.Account.FamilyID]
			report.DrawLimit = &n
			return report, nil
		}, true
	case "family-day-task":
		return feature.FamilyDayTask, true
	case "claim-family-day-task":
		return feature.ClaimFamilyDayTask, true
	case "today-animal":
		return feature.TodayAnimal, true
	case "family-report":
		return feature.FamilyReport, true
	case "help-friend-beach":
		target := r.URL.Query().Get("target")
		return func(ctx context.Context, s runtime.Session) (any, error) {
			return feature.HelpFriendBeach(ctx, s, target)
		}, true
	case "beach-help":
		target, kind := r.URL.Query().Get("target"), queryInt(r, "share_type")
		return func(ctx context.Context, s runtime.Session) (any, error) {
			return feature.BeachHelp(ctx, s, target, kind)
		}, true
	case "hit-candy":
		target, quality, amount := r.URL.Query().Get("target"), queryInt(r, "quality"), queryInt(r, "amount")
		return func(ctx context.Context, s runtime.Session) (any, error) {
			return feature.HitCandy(ctx, s, target, quality, amount)
		}, true
	case "build-up":
		return feature.BuildUp(queryInt(r, "amount"), queryInt(r, "star")), true
	case "set-piece":
		return feature.SetPiece(queryInt(r, "amount"), r.URL.Query().Get("useCommon") == "1"), true
	case "mine":
		return feature.Mine(queryInt(r, "quantity"), queryInt(r, "target_score")), true
	case "free-cannon":
		return feature.FreeCannon, true
	case "claim-boss-rewards":
		return feature.ClaimBossRewards, true
	case "six-energy":
		return feature.SixEnergy, true
	case "play-wheel":
		return feature.PlayWheel(queryInt(r, "amount")), true
	case "beach-step":
		return feature.BeachStep, true
	case "search-rice-cake":
		return feature.SearchRiceCake, true
	case "make-rice-cake":
		return feature.MakeRiceCake(queryInt(r, "amount"), mailCap), true
	case "add-firewood":
		return feature.AddFirewood(r.URL.Query().Get("target"), r.URL.Query().Get("quality")), true
	case "account-info":
		return feature.AccountInfo, true
	case "animal-board":
		return feature.AnimalBoard, true
	case "pull-animals":
		return feature.PullAnimals, true
	case "family-sign":
		return signOptions(r).Run, true
	case "sign-rewards":
		return feature.SignRewards, true
	case "daily-progress":
		return feature.DailyProgress, true
	case "refresh-boxes":
		return feature.RefreshBoxes, true
	case "friend-requests":
		return feature.FriendRequests, true
	case "approve-friends":
		return feature.ApproveFriends(q.Get("applicant")), true
	case "draw-pet":
		return feature.DrawCompanion, true
	case "piece-requests":
		return feature.DonationList, true
	case "guild-sign-status":
		return feature.GuildSignStatus, true
	case "guild-status":
		return feature.LoadGuildStatus, true
	case "cancel-pull":
		return feature.CancelPull, true
	case "unlock-workers":
		return feature.UnlockWorkers, true
	case "claim-guild-rewards":
		return feature.ClaimGuildRewards, true
	case "attack-help-boss":
		return feature.AttackHelpBossDelayed(s.schedulePrize), true
	case "use-shovels":
		target := q.Get("target")
		amount := queryInt(r, "amount")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.UseShovels(ctx, session, target, amount)
		}, true
	case "claim-beach":
		return feature.ClaimBeachLines, true
	case "exchange-beach":
		index := queryInt(r, "index")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			if q.Get("beach_all") == "1" {
				return feature.ExchangeBeachAll(ctx, session, index)
			}
			return feature.ExchangeBeach(ctx, session, index)
		}, true
	case "open-steam-box":
		return feature.OpenSteamBox, true
	case "exchange-rice-cake":
		target := queryInt(r, "target")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.ExchangeRiceCake(ctx, session, target)
		}, true
	case "throw-dice":
		amount := queryInt(r, "amount")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.ThrowDice(ctx, session, amount)
		}, true
	case "laba-bowl":
		flag := r.URL.Query().Get("flag")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.LabaBowl(ctx, session, flag)
		}, true
	case "hit-own-candy":
		amount := queryInt(r, "amount")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.HitOwnCandy(ctx, session, amount)
		}, true
	case "refresh-candy":
		return feature.RefreshCandy, true
	case "claim-mail":
		title := r.URL.Query().Get("title")
		itemType := r.URL.Query().Get("type")
		amount := queryInt(r, "amount")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.ClaimMail(ctx, session, title, itemType, amount, mailCap)
		}, true
	case "claim-mining-rewards":
		return feature.ClaimMiningRewards, true
	case "open-mining":
		return feature.OpenMining, true
	case "run-daily":
		return s.fullDaily(queryInt(r, "draw_limit"), q.Get("pets") == "1", q.Get("gift") == "1", q.Get("build") == "1"), true
	case "reward-sweep":
		return feature.RewardSweep, true
	case "claim-daily-tasks":
		return feature.ClaimDailyTasks, true
	case "attack-own-boss":
		mode := r.URL.Query().Get("mode")
		invite := r.URL.Query().Get("invite")
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.AttackOwnBoss(ctx, session, mode, invite)
		}, true
	case "catch-boxes":
		mode := r.URL.Query().Get("mode")
		if mode == "" {
			mode = feature.BoxOther
		}
		quality := queryInt(r, "quality")
		amount := queryInt(r, "amount")
		if amount == 0 {
			amount = 1
		}
		return func(ctx context.Context, session runtime.Session) (any, error) {
			return feature.CatchBoxes(ctx, session, mode, quality, amount)
		}, true
	default:
		return nil, false
	}
}

func queryInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(key))
	return n
}

// Keep the original activity-guild condition for construction and constrain
// potential recipients to accounts in this owner's live directory.
func (s *Server) fullDaily(limit int, pets, gift, build bool) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		opts := feature.DailyOptions{DrawLimit: limit, Pets: pets, Gift: gift, IsManaged: func(id string) bool {
			_, ok := s.dir.Get(id)
			return ok
		}}
		if build {
			settings, err := s.dir.Settings(ctx)
			if err != nil {
				return nil, err
			}
			opts.BuildFamily = settings["active_family_id"]
		}
		value, err := opts.Run(ctx, session)
		if receipt, ok := value.(feature.DailyRunReceipt); ok {
			if err != nil {
				receipt.Errors = append(receipt.Errors, err.Error())
			} else if receipt.Drawn > 0 && s.jobEnabled(session.Account.ID, "guild-daily") {
				daily, e := s.runGuildDaily(ctx, session)
				if issue := runtime.OutcomeError(daily, e); issue != nil {
					receipt.Errors = append(receipt.Errors, issue.Error())
				} else if g, ok := daily.(feature.GuildProgress); ok {
					receipt.GuildClaimed += g.Claimed
					receipt.Notes = append(receipt.Notes, g.LogDetail())
				}
			}
			return receipt, nil
		}
		return value, err
	}
}
