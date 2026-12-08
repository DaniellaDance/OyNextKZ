// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/analytics"
	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenantID, err := resolveTenant(p, r)
	if err != nil {
		writeErr(w, err)
		return
	}
	q := r.URL.Query()
	lang := strings.TrimSpace(q.Get("lang"))
	if lang != "" && !model.ValidLang(lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	from, to := q.Get("from"), q.Get("to")
	for _, v := range []string{from, to} {
		if v == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			writeErr(w, errBadRequest("dates must be YYYY-MM-DD"))
			return
		}
	}
	var rep analytics.Overview
	_ = s.st.Read(func(st *model.State) error {
		rep = analytics.BuildOverview(st, tenantID, from, to, lang, s.now())
		return nil
	})
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleExperimentReport(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	id := r.PathValue("id")
	var report analytics.ExperimentReport
	var found bool
	_ = s.st.Read(func(st *model.State) error {
		exp, ok := st.Experiments[id]
		if !ok || exp.TenantID != p.TenantID {
			return nil
		}
		report = analytics.ExperimentStats(st, exp)
		found = true
		return nil
	})
	if !found {
		writeErr(w, errNotFound("experiment "+id+" not found"))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

type experimentRequest struct {
	ID       string             `json:"id"`
	Block    string             `json:"block"`
	Variants []string           `json:"variants"`
	Split    map[string]float64 `json:"split"`
	Metric   string             `json:"metric"`
	Status   string             `json:"status"`
}

func (s *Server) handleExperimentList(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var items []model.Experiment
	_ = s.st.Read(func(st *model.State) error {
		items = analytics.ExperimentsForTenant(st, p.TenantID)
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) handleExperimentCreate(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req experimentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Block) == "" {
		writeErr(w, errBadRequest("block is required"))
		return
	}
	if len(req.Variants) < 2 {
		writeErr(w, errBadRequest("at least two variants are required"))
		return
	}
	split := map[string]float64{}
	if len(req.Split) == 0 {
		even := 1.0 / float64(len(req.Variants))
		for _, v := range req.Variants {
			split[v] = even
		}
	} else {
		total := 0.0
		for _, v := range req.Variants {
			if req.Split[v] < 0 {
				writeErr(w, errBadRequest("split values must be non-negative"))
				return
			}
			split[v] = req.Split[v]
			total += req.Split[v]
		}
		if total <= 0 {
			writeErr(w, errBadRequest("split must sum to a positive value"))
			return
		}
		for v := range split {
			split[v] = split[v] / total
		}
	}
	status := req.Status
	if status == "" {
		status = model.ExperimentRunning
	}
	if status != model.ExperimentRunning && status != model.ExperimentStopped {
		writeErr(w, errBadRequest("status must be running or stopped"))
		return
	}
	metric := req.Metric
	if metric == "" {
		metric = "ctr"
	}
	exp := model.Experiment{
		ID:        firstNonEmpty(req.ID, newID("exp_")),
		TenantID:  p.TenantID,
		Block:     req.Block,
		Variants:  req.Variants,
		Split:     split,
		Status:    status,
		Metric:    metric,
		CreatedAt: s.now(),
	}
	if err := s.st.Update(func(st *model.State) error {
		if _, exists := st.Experiments[exp.ID]; exists {
			return errConflict("experiment " + exp.ID + " already exists")
		}
		st.Experiments[exp.ID] = exp
		return nil
	}); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"experiment": exp})
}
