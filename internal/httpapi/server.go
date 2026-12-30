package httpapi

import (
	"context"
	"encoding/json"
	"errors"

	"net/http"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/account"
	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
	"github.com/oppositenum/maolaile/internal/store"
)

type Server struct {
	guildDaily     guildDailyStore
	materialLock   sync.Mutex
	pieceLock      sync.Mutex
	combatLock     sync.Mutex
	animalLock     sync.Mutex
	beachLock      sync.Mutex
	signWrite      sync.Mutex
	signLock       sync.RWMutex
	signRounds     signRounds
	scheduledSlots chan struct{}
	drawSlots      chan struct{}
	plans          plans
	prizes         pendingPrizes
	dir            *account.Directory
	client         *game.Client
}

func newServer(dir *account.Directory, client *game.Client) *Server {
	if client == nil {
		client = game.NewClient()
	}
	return &Server{dir: dir, client: client, scheduledSlots: make(chan struct{}, 5), drawSlots: make(chan struct{}, 3)}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/guild-daily", s.guildDailySettings)
	mux.HandleFunc("PUT /api/guild-daily", s.guildDailySettings)
	mux.HandleFunc("PUT /api/batch/jobs", s.batchJobs)
	mux.HandleFunc("POST /api/batch/actions/{name}", s.batch)
	s.animalRoutes(mux)
	s.memberRoutes(mux)
	s.legacy(mux)
	s.operations(mux)
	mux.HandleFunc("GET /api/accounts", s.listAccounts)
	mux.HandleFunc("POST /api/accounts", s.addAccount)
	mux.HandleFunc("GET /api/accounts/{id}", s.getAccount)
	mux.HandleFunc("GET /api/accounts/{id}/jobs", func(w http.ResponseWriter, r *http.Request) {
		rt, ok := s.dir.Get(r.PathValue("id"))
		if !ok {
			writeError(w, 404, "账号不存在")
			return
		}
		writeJSON(w, 200, taskSummary(rt))
	})
	mux.HandleFunc("GET /api/accounts/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		rt, ok := s.dir.Get(r.PathValue("id"))
		if !ok {
			writeError(w, 404, "账号不存在")
			return
		}
		writeJSON(w, 200, map[string]any{"logs": rt.Logs()})
	})
	mux.HandleFunc("DELETE /api/accounts/{id}", s.deleteAccount)
	mux.HandleFunc("POST /api/accounts/{id}/reconnect", s.reconnect)
	mux.HandleFunc("GET /api/accounts/{id}/play", s.play)
	mux.HandleFunc("PUT /api/accounts/{id}/settings", s.putSettings)
	mux.HandleFunc("POST /api/accounts/{id}/actions/{name}", s.runAction)
	return mux
}

func (s *Server) console(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "web/index.html")
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"accounts": s.dir.List()})
}

func (s *Server) addAccount(w http.ResponseWriter, r *http.Request) {
	body, ok := credentials(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	snap, err := s.dir.Add(ctx, body.Account, body.Password, s.client)
	if errors.Is(err, store.ErrOwnership) {
		writeError(w, 409, "此账号已绑定其他主账号")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	err := s.dir.Delete(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, account.ErrNotFound) {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	if errors.Is(err, store.ErrProtected) {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.forget(r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) reconnect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	snap, err := s.dir.Reconnect(ctx, r.PathValue("id"), s.client)
	if errors.Is(err, account.ErrNotFound) {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) play(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		id = r.URL.Query().Get("id")
	}
	rt, ok := s.dir.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	token := rt.Token()
	if token == "" {
		writeError(w, http.StatusConflict, "账号没有 token")
		return
	}
	http.Redirect(w, r, game.PlayURL(token), http.StatusTemporaryRedirect)
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	rt, ok := s.dir.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, rt.Snapshot())
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PullRows *string `json:"pull_rows"`
		Job      string  `json:"job"`
		Enabled  *bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "设置格式错误")
		return
	}
	if body.PullRows != nil {
		rows, err := cleanRows(*body.PullRows)
		if err != nil || rows == "" {
			writeError(w, 400, "拉取规则无效")
			return
		}
		snap, err := s.dir.SetPullRows(r.Context(), r.PathValue("id"), rows)
		if errors.Is(err, account.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "account not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, snap)
		return
	}
	if body.Job == "" || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "需要 pull_rows 或 job")
		return
	}
	rt, ok := s.dir.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	if err := s.setJob(rt, body.Job, *body.Enabled); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rt.Snapshot())
}

func (s *Server) repeatJob(name string) (runtime.Action, bool) {
	switch name {
	case "auto-draw":
		return s.scheduledDraw(false), true
	case "auto-dragon":
		return ownDragon, true
	case "auto-pieces":
		return nil, true // coordinator; executes outside the account queue
	case "morning-exchange":
		return feature.ExchangeAllEvents, true
	case "monday-mining":
		return feature.MondayMining, true
	case "auto-online":
		return s.onlineRound, true
	case "auto-shovels":
		return feature.CollectShovels, true
	case "morning-pull":
		return feature.PullAnimals, true
	case "reset-rows":
		return func(ctx context.Context, session runtime.Session) (any, error) {
			result, queryErr := feature.DoneUserPiece(ctx, session)
			if err := s.dir.ResetPullRows(ctx, session.Account.ID); err != nil {
				return nil, err
			}
			if queryErr != nil {
				return map[string]any{"rows_reset": true}, queryErr
			}
			return result, nil
		}, true
	case "auto-exchange-daily":
		return s.exchange(false), true
	case "auto-exchange-last":
		return s.exchange(true), true
	case "auto-pull":
		return feature.PullAnimals, true
	case "auto-steam":
		return nil, true // coordinator checks rotation before opening
	case "auto-wheel":
		return feature.PlayWheel(100), true
	case "auto-sign":
		return feature.FamilySign, true
	case "auto-boss-prize":
		return s.bossPrizes, true
	case "animal-baseline":
		return s.dir.RecordAnimals, true
	case "auto-mining":
		return feature.Mine(1, 0), true
	case "auto-beach":
		return feature.ScheduledBeach, true
	case "guild-daily":
		return s.runGuildDaily, true
	case "full-daily":
		return s.scheduledFullDaily, true
	case "reward-sweep":
		return feature.RewardSweep, true
	case "daily-tasks":
		return feature.ClaimDailyTasks, true
	case "mining-rewards":
		return feature.ClaimMiningRewards, true
	default:
		return nil, false
	}
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	rt, ok := s.dir.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	action, ok := s.actionByName(name, r)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown action")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), actionTimeout(name))
	defer cancel()
	value, err := s.dir.Execute(ctx, rt, s.client, name, action)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account_id": id,
		"action":     name,
		"result":     value,
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// ErrUnknown is reserved for action lookup failures outside HTTP status mapping.
var ErrUnknown = errors.New("unknown action")

func actionTimeout(name string) time.Duration {
	if name == "draw" || name == "mine" {
		return time.Hour
	}
	return 10 * time.Minute
}
