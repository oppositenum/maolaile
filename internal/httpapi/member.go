package httpapi

import (
	"net/http"
)

// The former second listener now shares the authenticated owner's directory.
// Reuse the same parameter validation, queue and settings as the primary API.
var memberActions = []string{
	"pullAnimal", "diamond", "familySign", "hitCandy", "attackBoss", "draw",
	"getBossPrize", "singleBossAttack", "setPiece", "attackMyBoss", "familyReward",
}

func (s *Server) memberRoutes(mux *http.ServeMux) {
	for _, path := range memberActions {
		action := legacyActions[path]
		mux.HandleFunc("GET /usr/"+path, func(w http.ResponseWriter, r *http.Request) {
			s.legacyDispatch(w, r, action)
		})
	}
	mux.HandleFunc("GET /usr/setPullRows", s.legacyPullRows)
	mux.HandleFunc("GET /usr/searchFamily", s.familySummary)
	mux.HandleFunc("GET /usr/getAllTokens", func(w http.ResponseWriter, r *http.Request) {
		entries := make([]map[string]string, 0)
		for _, a := range s.dir.List() {
			entries = append(entries, map[string]string{"id": a.ID, "name": a.Name})
		}
		writeJSON(w, 200, entries)
	})
	mux.HandleFunc("GET /adm/status", func(w http.ResponseWriter, r *http.Request) {
		list := s.dir.List()
		busy, queued, jobs := 0, 0, 0
		for _, a := range list {
			if a.Busy {
				busy++
			}
			queued += a.Queued
			jobs += len(a.Jobs)
		}
		writeJSON(w, 200, map[string]int{"accounts": len(list), "busy": busy, "queued": queued, "jobs": jobs})
	})
}
