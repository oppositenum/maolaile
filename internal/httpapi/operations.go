package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

func (s *Server) operations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", s.settings)
	mux.HandleFunc("PUT /api/settings", s.settings)
	mux.HandleFunc("GET /setConfig", s.settings)
	mux.HandleFunc("POST /api/coop/{name}", s.cooperate)
	mux.HandleFunc("GET /getServerURL", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(s.client.ServerURL)) })
	mux.HandleFunc("GET /login2", s.play)
	mux.HandleFunc("GET /getUser", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", r.URL.Query().Get("id"))
		s.getAccount(w, r)
	})
	mux.HandleFunc("GET /police.html", s.console)
	for path, name := range map[string]string{"allBeachHelp": "all-beach-help", "helpMeBeach": "help-me-beach", "sonAttackBoss": "son-attack-boss", "oneSonAttackBoss": "one-son-attack-boss", "makeFriendAttackMyBoss": "friend-attack-boss", "makeFriendGift": "friend-gift", "procMakeFriendGift": "family-gifts"} {
		mux.HandleFunc("GET /"+path, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("name", name); s.cooperate(w, r) })
	}
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	legacy := r.URL.Path == "/setConfig"
	if r.Method == "PUT" || legacy {
		var values map[string]string
		if legacy {
			q := r.URL.Query()
			switch key := q.Get("confKey"); key {
			case "pullAnimalGoStatus", "auto_pull_1", "auto_pull_2", "auto_pull_familyIds":
				s.legacyText(w, s.legacyAnimalSetting(r.Context(), key, q.Get("confValue")))
				return
			}
			values = map[string]string{q.Get("confKey"): q.Get("confValue")}
		} else if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&values) != nil {
			writeError(w, 400, "配置格式错误")
			return
		}
		if err := s.dir.SetSettings(r.Context(), values); err != nil {
			if errors.Is(err, store.ErrInvalidSetting) {
				writeError(w, 400, err.Error())
			} else {
				writeError(w, 500, "配置保存失败")
			}
			return
		}
		if legacy {
			s.legacyText(w, nil)
			return
		}
	}
	cfg, err := s.dir.Settings(r.Context())
	if err != nil {
		writeError(w, 500, "读取配置失败")
		return
	}
	writeJSON(w, 200, cfg)
}

func (s *Server) exchange(last bool) runtime.Action {
	return func(ctx context.Context, session runtime.Session) (any, error) {
		cfg, err := s.dir.Settings(ctx)
		if err != nil {
			return nil, err
		}
		if last {
			return feature.ProcExchangeLast(cfg)(ctx, session)
		}
		return feature.ProcExchangeDaily(cfg)(ctx, session)
	}
}

// No worker may wait on another account's queue. A coordinator only submits
// individual actions and receives their results outside all workers.
func (s *Server) queue(ctx context.Context, id, name string, action runtime.Action) (any, error) {
	rt, ok := s.dir.Get(id)
	if !ok {
		return nil, errors.New("组内账号未登录")
	}
	return s.dir.Execute(ctx, rt, s.client, name, action)
}

func (s *Server) cooperate(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Hour)
	defer cancel()
	cfg, err := s.dir.Settings(ctx)
	if err != nil {
		writeError(w, 500, "读取配置失败")
		return
	}
	name := r.PathValue("name")
	id := r.URL.Query().Get("id")
	group := queryInt(r, "group")
	if name == "one-son-attack-boss" && r.Method == "GET" {
		group = queryInt(r, "id")
	}
	members := s.dir.List()
	var accounts, recipients []string
	for _, a := range members {
		accounts = append(accounts, a.ID)
		if a.FamilyID != "" && a.FamilyID == cfg["friendGiftFamily"] {
			recipients = append(recipients, a.ID)
		}
	}
	list := func(key string) []string {
		if cfg[key] == "" {
			return nil
		}
		return strings.Split(cfg[key], ",")
	}
	var value any
	sugar, dice := cfg["active_name2"] == "糖果树", cfg["active_name"] == "骰子活动"
	if name == "help-me-beach" || name == "friend-attack-boss" || name == "friend-gift" {
		if _, ok := s.dir.Get(id); !ok {
			writeError(w, 404, "请选择一个已登录账号")
			return
		}
	}
	if (name == "friend-gift" || name == "family-gifts") && (len(list("friendGiftUids")) == 0 || !sugar && !dice) {
		writeError(w, 400, "请设置赠送账号和活动")
		return
	}
	switch name {
	case "piece-transfer":
		value, err = s.pieces(ctx, id, queryInt(r, "limit"), cfg)
	case "material-exchange":
		value, err = s.materialExchange(ctx, id, cfg)
	case "help-me-beach":
		value, err = feature.HelpMeBeach(ctx, s.queue, id, list("beachHelpUids"))
	case "all-beach-help":
		value, err = s.beachGroup(ctx, accounts, list("outbeachneedhelps"))
	case "friend-attack-boss":
		value, err = feature.MakeFriendAttackMyBoss(ctx, s.queue, id, accounts)
	case "friend-gift":
		value, err = feature.MakeFriendGift(ctx, s.queue, id, list("friendGiftUids"), sugar, dice)
	case "family-gifts":
		if len(recipients) == 0 {
			writeError(w, 400, "未配置有效收件公会")
			return
		}
		value, err = feature.ProcMakeFriendGift(ctx, s.queue, recipients, list("friendGiftUids"), sugar, dice)
	case "son-attack-boss", "one-son-attack-boss":
		keys := []string{"mmBoss1", "cowBoss1", "boss3"}
		single := name == "one-son-attack-boss"
		if single {
			if group < 1 || group > 6 {
				writeError(w, 400, "请选择 1 至 6 组")
				return
			}
			keys = []string{[]string{"newBoss1", "newBoss2", "newBoss3", "cowBoss1", "mmBoss1", "boss3"}[group-1]}
		}
		results := map[string]any{}
		for _, key := range keys {
			ids := list(key)
			if len(ids) == 0 {
				continue
			}
			for _, uid := range ids {
				if _, ok := s.dir.Get(uid); !ok {
					writeError(w, 400, "组内有未登录的账号")
					return
				}
			}
			results[key], err = feature.SonAttackBoss(ctx, s.queue, ids, single)
			if err != nil {
				break
			}
		}
		if err == nil && len(results) == 0 {
			err = errors.New("请先配置组队名单")
		}
		value = results
	default:
		writeError(w, 404, "未知协作任务")
		return
	}
	if r.Method == "GET" {
		s.legacyText(w, err)
		return
	}
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"result": value})
}
