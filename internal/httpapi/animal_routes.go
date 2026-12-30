package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (s *Server) animalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/animals", s.animalSettings)
	mux.HandleFunc("PUT /api/animals", s.animalSettings)
	mux.HandleFunc("POST /api/animals/repull", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Family string `json:"family_id"`
			Rows   string `json:"rows"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.Family == "" || req.Family == "0" {
			writeError(w, 400, "请指定公会和拉取规则")
			return
		}
		results, err := s.updateGroup(r.Context(), req.Family, req.Rows, true)
		if err != nil {
			writeError(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"results": results})
	})
	mux.HandleFunc("POST /api/animals/allocate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Apply *bool `json:"apply"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.Apply == nil {
			writeError(w, 400, "请明确选择预览或执行")
			return
		}
		report, err := s.allocate(r.Context(), *req.Apply)
		if err != nil {
			writeError(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, report)
	})
}
func (s *Server) updateGroup(ctx context.Context, family, raw string, repull bool) ([]outcome, error) {
	rows, err := cleanRows(raw)
	if err != nil || rows == "" {
		return nil, errors.New("无效的拉取规则")
	}
	if !s.animalLock.TryLock() {
		return nil, errAnimalBusy
	}
	defer s.animalLock.Unlock()
	group := s.animalMembers(family)
	if len(group) == 0 {
		return nil, errors.New("未找到匹配账号")
	}
	return s.changeRows(ctx, group, rows, repull && strings.TrimSpace(raw) != "0", 1), nil
}
func (s *Server) animalSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == "PUT" {
		p, readErr := s.dir.AnimalPlan(ctx)
		if readErr != nil {
			writeError(w, 500, "无法读取拉取规则")
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&p) != nil {
			writeError(w, 400, "动物规则格式错误")
			return
		}
		if err := validatePlan(&p, p.Morning); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		if err := s.dir.SaveAnimalPlan(ctx, p); err != nil {
			writeError(w, 400, "保存失败，请核对优先公会编号")
			return
		}
	}
	p, err := s.dir.AnimalPlan(ctx)
	if err != nil {
		writeError(w, 500, "无法读取拉取规则")
		return
	}
	writeJSON(w, 200, p)
}
func firstFailure(results []outcome) error {
	for _, r := range results {
		if r.Error != "" {
			return errors.New(r.Error)
		}
	}
	return nil
}
func (s *Server) legacyAnimalSetting(ctx context.Context, key, value string) error {
	p, err := s.dir.AnimalPlan(ctx)
	if err != nil {
		return err
	}
	switch key {
	case "pullAnimalGoStatus":
		if value != "0" && value != "1" {
			return errors.New("开关无效")
		}
		p.Periodic = value == "1"
	case "auto_pull_1":
		p.First = value
	case "auto_pull_2":
		p.Second = value
	case "auto_pull_familyIds":
		p.Favored = value
	default:
		return errors.New("配置项无效")
	}
	if err = validatePlan(&p, p.Morning); err != nil {
		return err
	}
	return s.dir.SaveAnimalPlan(ctx, p)
}
