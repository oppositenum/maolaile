package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

func (s *Server) legacy(mux *http.ServeMux) {
	s.compatibilityReports(mux)
	mux.HandleFunc("GET /login", s.play)
	mux.HandleFunc("GET /addAccount", s.legacyAdd)
	mux.HandleFunc("GET /deleteAccount", s.legacyDelete)

	mux.HandleFunc("GET /setPullRows", s.legacyPullRows)
	mux.HandleFunc("GET /setRunner", s.legacyRunner)
	for path, name := range legacyActions {
		mux.HandleFunc("GET /"+path, func(w http.ResponseWriter, r *http.Request) {
			s.legacyDispatch(w, r, name)
		})
	}
}

// The compatibility layer translates parameters only. Both APIs run the same actions.
var legacyActions = map[string]string{
	"enemy": "enemy", "policeEnemy": "police-enemy", "getUserInfo": "user-info", "updateUserData": "update-user-data", "listFriendBossCannon": "friend-boss-cannon", "helpWorldBeach": "help-world-beach", "checkToken": "check-online", "procExchangeDaily": "exchange-daily",
	"getMailPrizeWithEnergy": "claim-energy-mail", "exchangeXmas": "exchange-xmas", "doneUserPiece": "piece-status",
	"giftPiece": "gift-piece", "singleBossAttack": "single-boss-attack",
	"pullAnimal": "pull-animals", "procAllPullAnimals": "pull-animals",
	"familySign": "family-sign", "enterGoldMine": "refresh-boxes",
	"refreshCandyTree": "refresh-candy", "hitSelfCandy": "hit-own-candy",
	"diamond": "catch-boxes", "attackBoss": "attack-help-boss", "attackMyBoss": "attack-own-boss",
	"getFreeBossCannon": "free-cannon", "getBossPrize": "claim-boss-rewards",
	"familyReward": "claim-guild-rewards", "unlockWorker": "unlock-workers", "cancelFamilyRob": "cancel-pull",
	"useShovel": "use-shovels", "getBeachLineRewards": "claim-beach", "exchangeBeachReward": "exchange-beach",
	"openSteamBox": "open-steam-box", "exchangeRiceCake": "exchange-all-events", "exchangeRiceCake2": "exchange-rice-energy",
	"throwDice": "throw-dice", "getLabaPrize": "laba-bowl", "getMailPrize": "claim-mail",
	"getMiningScoreReward": "claim-mining-rewards", "procDailyTask": "run-daily",
	"useMiningItem5000": "mine", "sixEnergy": "six-energy", "playLuckyWheel": "play-wheel",
	"makeRiceCake": "make-rice-cake", "searchRiceCake": "search-rice-cake", "addFirewood": "add-firewood",
	"helpFriendBeach": "help-friend-beach", "beachHelp": "beach-help", "hitCandy": "hit-candy",
	"buildUp": "build-up", "setPiece": "set-piece", "draw": "draw",
	"getFamilyEnergy": "family-energy", "getFamilyDayTask": "claim-family-day-task", "getTodayAnimal": "today-animal",
}

func (s *Server) legacyAdd(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	_, err := s.dir.Add(ctx, r.URL.Query().Get("account"), r.URL.Query().Get("password"), s.client)
	s.legacyText(w, err)
}

func (s *Server) legacyDelete(w http.ResponseWriter, r *http.Request) {
	err := s.dir.Delete(r.Context(), r.URL.Query().Get("id"))
	if err == nil {
		s.forget(r.URL.Query().Get("id"))
	}
	s.legacyText(w, err)
}

func (s *Server) legacyRunner(w http.ResponseWriter, r *http.Request) {
	rt, ok := s.dir.Get(r.URL.Query().Get("id"))
	if !ok {
		s.legacyText(w, account.ErrNotFound)
		return
	}
	s.legacyText(w, s.setJob(rt, "auto-beach", r.URL.Query().Get("enabled") != "false"))
}

func (s *Server) legacyPullRows(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, family := q.Get("id"), q.Get("familyId")
	raw := q.Get("input")
	if family != "0" && family != "" && (len(id) < 8 || id == family && len(s.animalMembers(family)) > 0) {
		results, err := s.updateGroup(r.Context(), family, raw, r.URL.Path == "/setPullRows")
		if err == nil {
			err = firstFailure(results)
		}
		if err == nil && r.URL.Path == "/setPullRowsCount" {
			err = s.dir.SaveFamilyCount(r.Context(), family, raw)
		}
		s.legacyText(w, err)
		return
	}
	if (id == "" || id == "all") && family == "" {
		results, err := s.updateGroup(r.Context(), "", raw, false)
		if err == nil {
			err = firstFailure(results)
		}
		s.legacyText(w, err)
		return
	}
	rows, err := cleanRows(raw)
	if err != nil || rows == "" {
		writeError(w, 400, "规则无效")
		return
	}
	_, err = s.dir.SetPullRows(r.Context(), id, rows)
	s.legacyText(w, err)
}

func (s *Server) legacyDispatch(w http.ResponseWriter, r *http.Request, name string) {
	q := r.URL.Query()
	id, family := q.Get("id"), q.Get("familyId")
	if r.URL.Path == "/procDailyTask" && id == "" && family == "" {
		// The old runner was gated by ProcDailyTask. Only accounts opting
		// into the complete workflow may run it without explicit parameters.
		var rows []outcome
		for _, a := range s.dir.List() {
			if s.jobEnabled(a.ID, "full-daily") {
				rows = append(rows, outcome{ID: a.ID})
			}
		}
		if len(rows) == 0 {
			writeError(w, 409, "没有账号开启完整日常")
			return
		}
		s.runRows(r.Context(), "", "run-daily", s.fullDaily(100, true, true, true), rows, 3)
		writeJSON(w, 200, rows)
		return
	}
	if r.URL.Path == "/exchangeBeachReward" && !q.Has("beach_all") {
		q.Set("beach_all", "1")
	}
	if r.URL.Path == "/procAllPullAnimals" {
		report, err := s.allocate(r.Context(), true)
		if err == nil {
			err = firstFailure(report.Results)
		}
		s.legacyText(w, err)
		return
	}
	if (name == "pull-animals" || name == "family-sign") && family == "" && id == "" {
		id = "all"
	}
	report := false
	switch name {
	case "user-info", "check-online", "enemy", "friend-boss-cannon":
		report = true
	case "police-enemy":
		if id == "" || id == "all" || family != "" {
			http.Error(w, "请指定单账号", 400)
			return
		}
		q.Set("target", q.Get("targetUid"))
	case "gift-piece":
		q.Set("piece", id)
		q.Set("target", q.Get("toUid"))
		id = q.Get("fromUid")
		if family != "" || id == "" || id == "all" {
			http.Error(w, "请指定赠送账号", 400)
			return
		}
	case "piece-status", "claim-energy-mail":
		report = true
	case "catch-boxes":
		mode := feature.BoxOther
		switch q.Get("flag") {
		case "1":
			mode = feature.BoxKeep
		case "3":
			mode = feature.BoxOnce
		}
		q.Set("mode", mode)
	case "use-shovels", "help-friend-beach", "beach-help", "hit-candy":
		if q.Get("target") == "" {
			q.Set("target", q.Get("toid"))
		}
	case "family-energy", "claim-family-day-task":
		if id != "" {
			family = id
		}
		if family == "" || family == "0" {
			s.legacyText(w, account.ErrNotFound)
			return
		}
		report = true
	case "today-animal", "search-rice-cake":
		report = true
	}
	r.URL.RawQuery = q.Encode()
	action, ok := s.actionByName(name, r)
	if !ok {
		http.Error(w, "未接入该动作", 501)
		return
	}
	rt, exists := s.dir.Get(id)
	if !exists && family == "" && id != "" && id != "0" && id != "all" && len(id) < 8 {
		switch name {
		case "throw-dice", "user-info", "build-up", "set-piece", "search-rice-cake", "make-rice-cake", "unlock-workers", "claim-guild-rewards", "mine":
			family = id
		}
	}
	if family != "" && family != "0" || id == "all" || id == "0" && name == "play-wheel" {
		if family == "0" {
			family = ""
		}
		var minimum int64
		if name == "user-info" && q.Get("beachItems182") != "" {
			var err error
			minimum, err = strconv.ParseInt(q.Get("beachItems182"), 10, 64)
			if err != nil || minimum < 0 {
				writeError(w, 400, "海滩道具数量必须是非负整数")
				return
			}
		}
		results := s.forAccounts(r.Context(), family, name, action)
		if len(results) == 0 {
			s.legacyText(w, account.ErrNotFound)
			return
		}
		if name == "user-info" {
			totals := make(map[string]any)
			var ids strings.Builder
			var missing []string
			for _, row := range results {
				info, ok := row.Result.(feature.UserInfo)
				if !ok || info.BeachItems182 == nil {
					missing = append(missing, row.ID)
					continue
				}
				if *info.BeachItems182 >= minimum {
					totals[row.ID] = *info.BeachItems182
					ids.WriteString(row.ID + ",")
				}
			}
			totals["ids"] = ids.String()
			if len(missing) > 0 {
				totals["unavailable"] = missing
			}
			writeJSON(w, 200, totals)
			return
		}
		if name == "family-energy" || name == "claim-family-day-task" {
			rows := legacyReportRows(results)
			if name == "family-energy" {
				for _, result := range results {
					if energy, ok := result.Result.(feature.EnergyReport); ok && energy.DrawLimit != nil {
						rows = append([]map[string]string{{"key": "1日摇能量设置", "value": strconv.Itoa(*energy.DrawLimit)}}, rows...)
						break
					}
				}
			}
			writeJSON(w, 200, rows)
			return
		}
		if report {
			writeJSON(w, 200, results)
			return
		}
		for _, res := range results {
			if res.Error != "" {
				s.legacyText(w, errors.New("部分账号执行失败，请查看各账号日志"))
				return
			}
		}
		s.legacyText(w, nil)
		return
	}
	if !exists {
		s.legacyText(w, account.ErrNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actionTimeout(name))
	defer cancel()
	value, err := s.dir.Execute(ctx, rt, s.client, name, action)
	err = runtime.OutcomeError(value, err)
	if info, ok := value.(feature.UserInfo); ok && name == "user-info" && err == nil {
		writeJSON(w, 200, info.Legacy())
		return
	}
	if report && err == nil {
		writeJSON(w, 200, value)
		return
	}
	s.legacyText(w, err)
}

func (s *Server) legacyText(w http.ResponseWriter, err error) {
	if errors.Is(err, account.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
		http.Error(w, "FAIL", http.StatusNotFound)
		return
	}
	if errors.Is(err, store.ErrProtected) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_, _ = w.Write([]byte("SUCCESS"))
}
