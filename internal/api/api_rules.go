// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

type ruleRequest struct {
	Kind       string  `json:"kind"`
	ContentID  string  `json:"content_id"`
	Topic      string  `json:"topic"`
	Weight     float64 `json:"weight"`
	Limit      int     `json:"limit"`
	Priority   int     `json:"priority"`
	Active     *bool   `json:"active"`
	ActiveFrom string  `json:"active_from"`
	ActiveTo   string  `json:"active_to"`
}

func (s *Server) handleRuleList(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	items := make([]model.Rule, 0)
	_ = s.st.Read(func(st *model.State) error {
		for _, rule := range st.Rules {
			if rule.TenantID == p.TenantID {
				items = append(items, rule)
			}
		}
		return nil
	})
	sort.Slice(items, func(i, j int) bool {
		if items[i].Priority != items[j].Priority {
			return items[i].Priority > items[j].Priority
		}
		return items[i].ID < items[j].ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) handleRuleCreate(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req ruleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	rule, err := req.validate()
	if err != nil {
		writeErr(w, err)
		return
	}
	rule.ID = newID("rule_")
	rule.TenantID = p.TenantID
	rule.CreatedAt = s.now()
	if err := s.st.Update(func(st *model.State) error {
		st.Rules[rule.ID] = rule
		return nil
	}); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rule": rule})
}

func (s *Server) handleRulePatch(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	id := r.PathValue("id")
	var req ruleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	var updated model.Rule
	err := s.st.Update(func(st *model.State) error {
		rule, ok := st.Rules[id]
		if !ok || rule.TenantID != p.TenantID {
			return errNotFound("rule " + id + " not found")
		}
		if req.Kind != "" {
			rule.Kind = req.Kind
		}
		if req.ContentID != "" {
			rule.ContentID = req.ContentID
		}
		if req.Topic != "" {
			rule.Topic = req.Topic
		}
		if req.Weight != 0 {
			rule.Weight = req.Weight
		}
		if req.Limit != 0 {
			rule.Limit = req.Limit
		}
		if req.Priority != 0 {
			rule.Priority = req.Priority
		}
		if req.Active != nil {
			rule.Active = *req.Active
		}
		if req.ActiveFrom != "" {
			t, err := parseTime(req.ActiveFrom)
			if err != nil {
				return errBadRequest("active_from: " + err.Error())
			}
			rule.ActiveFrom = &t
		}
		if req.ActiveTo != "" {
			t, err := parseTime(req.ActiveTo)
			if err != nil {
				return errBadRequest("active_to: " + err.Error())
			}
			rule.ActiveTo = &t
		}
		if err := validateRule(rule); err != nil {
			return err
		}
		st.Rules[id] = rule
		updated = rule
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": updated})
}

func (req ruleRequest) validate() (model.Rule, error) {
	rule := model.Rule{
		Kind:      strings.ToLower(strings.TrimSpace(req.Kind)),
		ContentID: req.ContentID,
		Topic:     strings.ToLower(strings.TrimSpace(req.Topic)),
		Weight:    req.Weight,
		Limit:     req.Limit,
		Priority:  req.Priority,
		Active:    true,
	}
	if req.Active != nil {
		rule.Active = *req.Active
	}
	if req.ActiveFrom != "" {
		t, err := parseTime(req.ActiveFrom)
		if err != nil {
			return rule, errBadRequest("active_from: " + err.Error())
		}
		rule.ActiveFrom = &t
	}
	if req.ActiveTo != "" {
		t, err := parseTime(req.ActiveTo)
		if err != nil {
			return rule, errBadRequest("active_to: " + err.Error())
		}
		rule.ActiveTo = &t
	}
	if err := validateRule(rule); err != nil {
		return rule, err
	}
	return rule, nil
}

func validateRule(rule model.Rule) error {
	switch rule.Kind {
	case model.RuleExclude, model.RulePromote:
		if rule.ContentID == "" {
			return errBadRequest("content_id is required for " + rule.Kind)
		}
		if rule.Kind == model.RulePromote && (rule.Weight < 0 || rule.Weight > 5) {
			return errBadRequest("weight must be within 0..5")
		}
	case model.RuleTopicLimit:
		if rule.Topic == "" {
			return errBadRequest("topic is required for topic_limit")
		}
		if rule.Limit < 1 || rule.Limit > 20 {
			return errBadRequest("limit must be within 1..20")
		}
	default:
		return errBadRequest("kind must be promote, exclude or topic_limit")
	}
	return nil
}
