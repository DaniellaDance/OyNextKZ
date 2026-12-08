// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"net/http"

	"github.com/DaniellaDance/OyNextKZ/internal/analytics"
	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/events"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
)

type eventInput struct {
	EventID      string  `json:"event_id"`
	SubjectID    string  `json:"subject_id"`
	SessionID    string  `json:"session_id"`
	ContentID    string  `json:"content_id"`
	Type         string  `json:"type"`
	Lang         string  `json:"lang"`
	ExperimentID string  `json:"experiment_id"`
	Variant      string  `json:"variant"`
	Timestamp    string  `json:"timestamp"`
	Value        float64 `json:"value"`
}

func (in eventInput) toModel(tenantID string) model.Event {
	ts, _ := parseTime(in.Timestamp)
	return model.Event{
		EventID:      in.EventID,
		TenantID:     tenantID,
		SubjectID:    in.SubjectID,
		SessionID:    in.SessionID,
		ContentID:    in.ContentID,
		Type:         in.Type,
		Lang:         in.Lang,
		ExperimentID: in.ExperimentID,
		Variant:      in.Variant,
		Timestamp:    ts,
		Value:        in.Value,
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var payload struct {
		Events []eventInput `json:"events"`
		eventInput
	}
	if err := decodeJSON(w, r, &payload); err != nil {
		writeErr(w, err)
		return
	}
	inputs := payload.Events
	if len(inputs) == 0 && (payload.SubjectID != "" || payload.EventID != "" || payload.Type != "") {
		inputs = []eventInput{payload.eventInput}
	}
	if len(inputs) == 0 {
		writeErr(w, errBadRequest("events[] must contain at least one event"))
		return
	}
	if len(inputs) > 500 {
		writeErr(w, &apiError{Status: http.StatusRequestEntityTooLarge, Code: "too_many_events", Message: "at most 500 events per request"})
		return
	}
	now := s.now()
	results := make([]events.Result, 0, len(inputs))
	err := s.st.Update(func(st *model.State) error {
		for _, in := range inputs {
			ev := in.toModel(p.TenantID)
			if ev.EventID == "" {
				ev.EventID = newID("ev_")
			}
			results = append(results, events.Process(st, ev, s.limiter, events.DefaultConfig(), now))
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	accepted, rejected := 0, 0
	for _, res := range results {
		if res.Accepted {
			accepted++
		} else {
			rejected++
		}
	}
	s.metrics.addEvents(int64(accepted))
	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted": accepted,
		"rejected": rejected,
		"results":  results,
	})
}

// ---------- recommendations ----------

type recommendationRequest struct {
	SubjectID string   `json:"subject_id"`
	SessionID string   `json:"session_id"`
	Lang      string   `json:"lang"`
	Block     string   `json:"block"`
	Limit     int      `json:"limit"`
	Exclude   []string `json:"exclude"`
}

func (s *Server) handleRecommendations(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req recommendationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.SubjectID == "" && req.SessionID == "" {
		writeErr(w, errBadRequest("subject_id or session_id is required"))
		return
	}
	now := s.now()
	var resp recommend.Response
	err := s.st.Update(func(st *model.State) error {
		resp = recommend.Generate(r.Context(), st, recommend.Request{
			TenantID:   p.TenantID,
			SubjectID:  req.SubjectID,
			SessionID:  req.SessionID,
			Lang:       req.Lang,
			Block:      req.Block,
			Limit:      req.Limit,
			ExcludeIDs: req.Exclude,
		}, now, recommend.Options{Scorer: s.scorer, ModelWeight: s.modelWeight})
		if resp.ExperimentID != "" {
			subject := req.SubjectID
			if subject == "" {
				subject = req.SessionID
			}
			analytics.AddVariantStats(st, resp.ExperimentID, resp.Variant, subject, analytics.VariantDelta{Exposures: 1})
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	resp.Block = firstNonEmpty(req.Block, "home_top")
	writeJSON(w, http.StatusOK, resp)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
