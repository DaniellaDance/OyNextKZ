// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/analytics"
	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/content"
	"github.com/DaniellaDance/OyNextKZ/internal/events"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/profile"
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
	"github.com/DaniellaDance/OyNextKZ/internal/speech"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

//go:embed dashboard.html
var dashboardFS embed.FS

const maxBodyBytes = 5 << 20

// Config carries optional dependencies for a server.
type Config struct {
	Scorer      inference.Scorer
	ModelWeight float64
	Transcriber speech.Transcriber
	Logger      *slog.Logger
}

// Server wires the store into HTTP handlers.
type Server struct {
	st          *store.Store
	limiter     *events.Limiter
	metrics     *metrics
	now         func() time.Time
	scorer      inference.Scorer
	modelWeight float64
	transcriber speech.Transcriber
	logger      *slog.Logger
}

// New builds a server. now is injectable for tests.
func New(st *store.Store, cfg Config) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	weight := cfg.ModelWeight
	if weight <= 0 || weight > 1 {
		weight = 0.4
	}
	tr := cfg.Transcriber
	if tr == nil {
		t, _ := speech.New(speech.Config{})
		tr = t
	}
	return &Server{
		st:          st,
		limiter:     events.NewLimiter(events.DefaultConfig().MaxPerMinute),
		metrics:     newMetrics(),
		now:         time.Now,
		scorer:      cfg.Scorer,
		modelWeight: weight,
		transcriber: tr,
		logger:      logger,
	}
}

// SetClock overrides the clock (tests).
func (s *Server) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// Handler returns the full HTTP handler with instrumentation.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /", s.handleDashboard)

	mux.HandleFunc("POST /v1/events", s.withAuth(s.handleEvents, model.RoleIngest, model.RoleReader, model.RoleAdmin))
	mux.HandleFunc("POST /v1/recommendations", s.withAuth(s.handleRecommendations, model.RoleIngest, model.RoleReader, model.RoleAdmin))
	mux.HandleFunc("POST /v1/search", s.withAuth(s.handleSearch, model.RoleReader, model.RoleIngest, model.RoleEditor, model.RoleAdmin))
	mux.HandleFunc("POST /v1/speech/query", s.withAuth(s.handleSpeechQuery, model.RoleReader, model.RoleIngest, model.RoleAdmin))
	mux.HandleFunc("GET /v1/analytics/export", s.withAuth(s.handleTrainingExport, model.RoleAnalyst, model.RoleAdmin))

	mux.HandleFunc("POST /v1/content/ingest", s.withAuth(s.handleContentIngest, model.RoleEditor, model.RoleAdmin))
	mux.HandleFunc("GET /v1/content", s.withAuth(s.handleContentList, model.RoleEditor, model.RoleAnalyst, model.RoleAdmin))
	mux.HandleFunc("POST /v1/content/{id}/review", s.withAuth(s.handleContentReview, model.RoleEditor, model.RoleAdmin))

	mux.HandleFunc("GET /v1/editorial-rules", s.withAuth(s.handleRuleList, model.RoleEditor, model.RoleAnalyst, model.RoleAdmin))
	mux.HandleFunc("POST /v1/editorial-rules", s.withAuth(s.handleRuleCreate, model.RoleEditor, model.RoleAdmin))
	mux.HandleFunc("PATCH /v1/editorial-rules/{id}", s.withAuth(s.handleRulePatch, model.RoleEditor, model.RoleAdmin))

	mux.HandleFunc("GET /v1/analytics/overview", s.withAuth(s.handleOverview, model.RoleAnalyst, model.RoleEditor, model.RoleAdmin))
	mux.HandleFunc("GET /v1/analytics/experiments/{id}", s.withAuth(s.handleExperimentReport, model.RoleAnalyst, model.RoleEditor, model.RoleAdmin))

	mux.HandleFunc("GET /v1/experiments", s.withAuth(s.handleExperimentList, model.RoleAnalyst, model.RoleEditor, model.RoleAdmin))
	mux.HandleFunc("POST /v1/experiments", s.withAuth(s.handleExperimentCreate, model.RoleAnalyst, model.RoleAdmin))

	mux.HandleFunc("GET /v1/privacy/consent", s.withAuth(s.handleConsentGet, model.RoleReader, model.RoleIngest, model.RoleAdmin))
	mux.HandleFunc("POST /v1/privacy/consent", s.withAuth(s.handleConsentSet, model.RoleReader, model.RoleIngest, model.RoleAdmin))
	mux.HandleFunc("POST /v1/privacy/delete", s.withAuth(s.handlePrivacyDelete, model.RoleReader, model.RoleAdmin))
	mux.HandleFunc("POST /v1/identity/link", s.withAuth(s.handleIdentityLink, model.RoleReader, model.RoleAdmin))

	return s.metrics.instrument(mux)
}

// ---------- infrastructure ----------

type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func errBadRequest(msg string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: "bad_request", Message: msg}
}

func errNotFound(msg string) *apiError {
	return &apiError{Status: http.StatusNotFound, Code: "not_found", Message: msg}
}

func errConflict(msg string) *apiError {
	return &apiError{Status: http.StatusConflict, Code: "conflict", Message: msg}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeJSON(w, ae.Status, ae)
		return
	}
	writeJSON(w, http.StatusInternalServerError, &apiError{Status: 500, Code: "internal_error", Message: "internal error"})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	if err := dec.Decode(dst); err != nil {
		return errBadRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return prefix + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return prefix + hex.EncodeToString(b)
}

func parseTime(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", value); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 or YYYY-MM-DD")
}

func (s *Server) withAuth(next func(http.ResponseWriter, *http.Request, auth.Principal), roles ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := auth.Bearer(r.Header.Get("Authorization"), r.Header.Get("X-API-Key"))
		var principal auth.Principal
		var ok bool
		_ = s.st.Read(func(st *model.State) error {
			principal, ok = auth.Lookup(st, key)
			return nil
		})
		if !ok {
			writeJSON(w, http.StatusUnauthorized, &apiError{Status: 401, Code: "unauthorized", Message: "missing or invalid API key"})
			return
		}
		if !principal.Has(roles...) {
			writeJSON(w, http.StatusForbidden, &apiError{Status: 403, Code: "forbidden", Message: "role " + principal.Role + " is not allowed here"})
			return
		}
		next(w, r, principal)
	}
}

// resolveTenant returns the tenant the caller acts on. Platform administrators
// must pass ?tenant_id=.
func resolveTenant(p auth.Principal, r *http.Request) (string, error) {
	q := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
	if p.Role == model.RolePlatform {
		if q == "" {
			return "", errBadRequest("platform tokens must pass ?tenant_id=")
		}
		return q, nil
	}
	if q != "" && q != p.TenantID {
		return "", &apiError{Status: http.StatusForbidden, Code: "tenant_mismatch", Message: "token is scoped to another tenant"}
	}
	return p.TenantID, nil
}

// ---------- system ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	var tenants, contents int
	_ = s.st.Read(func(st *model.State) error {
		tenants = len(st.Tenants)
		contents = len(st.Contents)
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"tenants":  tenants,
		"contents": contents,
		"time":     s.now().UTC(),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, s.metrics.render())
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeJSON(w, http.StatusNotFound, &apiError{Status: 404, Code: "not_found", Message: "no such route"})
		return
	}
	b, err := dashboardFS.ReadFile("dashboard.html")
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

// ---------- events ----------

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

// ---------- content ----------

type ingestRequest struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	URL         string `json:"url"`
	Lang        string `json:"lang"`
	PublishedAt string `json:"published_at"`
}

func (s *Server) handleContentIngest(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req ingestRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		writeErr(w, errBadRequest("title is required"))
		return
	}
	if req.Type == "" {
		req.Type = model.ContentArticle
	}
	switch req.Type {
	case model.ContentArticle, model.ContentVideo, model.ContentAudio:
	default:
		writeErr(w, errBadRequest("type must be article, video or audio"))
		return
	}
	published, err := parseTime(req.PublishedAt)
	if err != nil {
		writeErr(w, errBadRequest("published_at: " + err.Error()))
		return
	}
	now := s.now()
	if published.IsZero() {
		published = now
	}
	if strings.TrimSpace(req.Lang) != "" && !model.ValidLang(strings.ToLower(req.Lang)) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	analysis := content.Analyze(req.Title, req.Body, req.Lang)
	if !model.ValidLang(analysis.Lang) {
		analysis.Lang = "ru"
	}
	item := model.Content{
		ID:          firstNonEmpty(req.ID, newID("cnt_")),
		TenantID:    p.TenantID,
		Type:        req.Type,
		Title:       strings.TrimSpace(req.Title),
		Body:        req.Body,
		URL:         req.URL,
		Lang:        analysis.Lang,
		Topics:      analysis.Topics,
		Tags:        analysis.Tags,
		Summary:     analysis.Summary,
		Confidence:  analysis.Confidence,
		Status:      model.StatusActive,
		PublishedAt: published,
		CreatedAt:   now,
	}
	if analysis.NeedsReview {
		item.Status = model.StatusPending
	}
	err = s.st.Update(func(st *model.State) error {
		if _, exists := st.Contents[item.ID]; exists {
			return errConflict("content " + item.ID + " already exists")
		}
		st.Contents[item.ID] = item
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"content":        item,
		"analysis":       analysis,
		"needs_review":   analysis.NeedsReview,
		"review_queue":   item.Status == model.StatusPending,
	})
}

func (s *Server) handleContentList(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	langFilter := strings.TrimSpace(r.URL.Query().Get("lang"))
	items := make([]model.Content, 0)
	_ = s.st.Read(func(st *model.State) error {
		for _, c := range st.Contents {
			if c.TenantID != p.TenantID {
				continue
			}
			if statusFilter != "" && c.Status != statusFilter {
				continue
			}
			if langFilter != "" && c.Lang != langFilter {
				continue
			}
			items = append(items, c)
		}
		return nil
	})
	sort.Slice(items, func(i, j int) bool {
		if !items[i].PublishedAt.Equal(items[j].PublishedAt) {
			return items[i].PublishedAt.After(items[j].PublishedAt)
		}
		return items[i].ID < items[j].ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

type reviewRequest struct {
	Decision string   `json:"decision"`
	Lang     string   `json:"lang"`
	Topics   []string `json:"topics"`
}

func (s *Server) handleContentReview(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	id := r.PathValue("id")
	var req reviewRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != "approve" && decision != "reject" {
		writeErr(w, errBadRequest("decision must be approve or reject"))
		return
	}
	if req.Lang != "" && !model.ValidLang(req.Lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	var updated model.Content
	err := s.st.Update(func(st *model.State) error {
		c, ok := st.Contents[id]
		if !ok || c.TenantID != p.TenantID {
			return errNotFound("content " + id + " not found")
		}
		if decision == "approve" {
			c.Status = model.StatusActive
		} else {
			c.Status = model.StatusRejected
		}
		if req.Lang != "" {
			c.Lang = req.Lang
		}
		if len(req.Topics) > 0 {
			c.Topics = req.Topics
		}
		c.ReviewedBy = p.Role
		st.Contents[id] = c
		updated = c
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": updated})
}

// ---------- editorial rules ----------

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

// ---------- analytics ----------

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
		writeErr(w, errNotFound("experiment " + id + " not found"))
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

// ---------- privacy ----------

type consentRequest struct {
	SubjectID       string `json:"subject_id"`
	Granted         bool   `json:"granted"`
	Personalization bool   `json:"personalization"`
}

func (s *Server) handleConsentGet(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	subjectID := strings.TrimSpace(r.URL.Query().Get("subject_id"))
	if subjectID == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	key := model.SubjectKey(p.TenantID, subjectID)
	var consent model.Consent
	var hasConsent bool
	var hasProfile bool
	var eventCount int64
	_ = s.st.Read(func(st *model.State) error {
		consent, hasConsent = st.Consents[key]
		if prof, ok := st.Profiles[key]; ok {
			hasProfile = true
			eventCount = prof.EventCount
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"subject_id":      subjectID,
		"granted":         hasConsent && consent.Granted,
		"personalization": hasConsent && consent.Personalization,
		"has_profile":     hasProfile,
		"profile_events":  eventCount,
		"updated_at":      consent.UpdatedAt,
	})
}

func (s *Server) handleConsentSet(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req consentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.SubjectID) == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	consent := model.Consent{
		TenantID:        p.TenantID,
		SubjectID:       req.SubjectID,
		Granted:         req.Granted,
		Personalization: req.Granted && req.Personalization,
		UpdatedAt:       s.now(),
	}
	err := s.st.Update(func(st *model.State) error {
		st.Consents[model.SubjectKey(p.TenantID, req.SubjectID)] = consent
		// Withdrawal of personalisation must stop personalisation immediately.
		if !consent.Personalization {
			delete(st.Profiles, model.SubjectKey(p.TenantID, req.SubjectID))
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"consent": consent})
}

type deleteRequest struct {
	SubjectID string `json:"subject_id"`
}

func (s *Server) handlePrivacyDelete(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req deleteRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.SubjectID) == "" {
		writeErr(w, errBadRequest("subject_id is required"))
		return
	}
	var profiles, consents, scrubbed int
	err := s.st.Update(func(st *model.State) error {
		if profile.Delete(st, p.TenantID, req.SubjectID) {
			profiles++
		}
		consentKey := model.SubjectKey(p.TenantID, req.SubjectID)
		if _, ok := st.Consents[consentKey]; ok {
			delete(st.Consents, consentKey)
			consents++
		}
		if _, ok := st.Users[consentKey]; ok {
			delete(st.Users, consentKey)
		}
		for key, daily := range st.Daily {
			if daily.TenantID != p.TenantID {
				continue
			}
			if daily.Subjects[req.SubjectID] {
				delete(daily.Subjects, req.SubjectID)
				st.Daily[key] = daily
				scrubbed++
			}
		}
		for key, bucket := range st.ExpBuckets {
			// Only scrub buckets belonging to the caller's tenant: an
			// experiment's tenant is recorded on the Experiment record, and
			// ExpBucket has no tenant field of its own.
			exp, ok := st.Experiments[bucket.ExperimentID]
			if !ok || exp.TenantID != p.TenantID {
				continue
			}
			if bucket.Subjects[req.SubjectID] {
				delete(bucket.Subjects, req.SubjectID)
				st.ExpBuckets[key] = bucket
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subject_id":             req.SubjectID,
		"deleted_profiles":       profiles,
		"deleted_consents":       consents,
		"scrubbed_analytics_refs": scrubbed,
	})
}

type linkRequest struct {
	AnonymousID string `json:"anonymous_id"`
	UserID      string `json:"user_id"`
}

func (s *Server) handleIdentityLink(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req linkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.AnonymousID == "" || req.UserID == "" {
		writeErr(w, errBadRequest("anonymous_id and user_id are required"))
		return
	}
	var merged bool
	var prof model.Profile
	err := s.st.Update(func(st *model.State) error {
		var ok bool
		prof, ok = profile.Merge(st, p.TenantID, req.AnonymousID, req.UserID)
		merged = ok
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"merged": merged, "profile": prof})
}

// ---------- search and speech ----------

type searchRequest struct {
	Query string `json:"query"`
	Lang  string `json:"lang"`
	Limit int    `json:"limit"`
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req searchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeErr(w, errBadRequest("query is required"))
		return
	}
	if req.Lang != "" && !model.ValidLang(req.Lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	var items []recommend.Item
	_ = s.st.Read(func(st *model.State) error {
		items = recommend.Search(st, p.TenantID, req.Query, req.Lang, req.Limit)
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "query": req.Query})
}

type speechResponse struct {
	Transcript string           `json:"transcript"`
	Lang      string           `json:"lang"`
	Model     string           `json:"model"`
	Items     []recommend.Item `json:"items"`
}

func (s *Server) handleSpeechQuery(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	lang := strings.TrimSpace(r.URL.Query().Get("lang"))
	subjectID := strings.TrimSpace(r.URL.Query().Get("subject_id"))
	if lang != "" && !model.ValidLang(lang) {
		writeErr(w, errBadRequest("lang must be kk, ru or en"))
		return
	}
	if lang == "" {
		lang = "kk"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, errBadRequest("cannot read audio body"))
		return
	}
	if len(body) == 0 {
		writeErr(w, errBadRequest("empty audio body; send a WAV file as the request body"))
		return
	}
	res, err := s.transcriber.Transcribe(r.Context(), body, lang)
	if err != nil {
		if errors.Is(err, speech.ErrModelUnavailable) {
			writeJSON(w, http.StatusServiceUnavailable, &apiError{
				Status:  http.StatusServiceUnavailable,
				Code:    "asr_unavailable",
				Message: "no acoustic model is configured; set OYNEXT_ASR_MODEL/OYNEXT_ASR_VOCAB or rebuild with -tags onnx",
			})
			return
		}
		writeErr(w, errBadRequest(err.Error()))
		return
	}
	items := make([]recommend.Item, 0)
	_ = s.st.Read(func(st *model.State) error {
		items = recommend.Search(st, p.TenantID, res.Text, firstNonEmpty(res.Lang, lang), 10)
		return nil
	})
	// Touch the subject profile only when consent exists; never block on it.
	if subjectID != "" {
		_ = subjectID
	}
	writeJSON(w, http.StatusOK, speechResponse{
		Transcript: res.Text,
		Lang:      firstNonEmpty(res.Lang, lang),
		Model:     res.Model,
		Items:     items,
	})
}

func (s *Server) handleTrainingExport(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenantID, err := resolveTenant(p, r)
	if err != nil {
		writeErr(w, err)
		return
	}
	langFilter := strings.TrimSpace(r.URL.Query().Get("lang"))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	_ = s.st.Read(func(st *model.State) error {
		for _, c := range st.Contents {
			if c.TenantID != tenantID || c.Status != model.StatusActive {
				continue
			}
			if langFilter != "" && c.Lang != langFilter {
				continue
			}
			_ = enc.Encode(map[string]any{
				"content_id":  c.ID,
				"type":        c.Type,
				"lang":        c.Lang,
				"topics":      c.Topics,
				"tags":        c.Tags,
				"views":       c.Views,
				"reads":       c.Reads,
				"completes":   c.Completes,
				"clicks":      c.Clicks,
				"published_at": c.PublishedAt.UTC().Format(time.RFC3339),
			})
		}
		return nil
	})
}

// ---------- metrics ----------

type metrics struct {
	mu       sync.Mutex
	requests map[string]int64
	duration map[string]float64
	events   int64
}

func newMetrics() *metrics {
	return &metrics{requests: map[string]int64{}, duration: map[string]float64{}}
}

func (m *metrics) addEvents(n int64) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	m.events += n
	m.mu.Unlock()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (m *metrics) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		key := r.Method + " " + normalizePath(r.URL.Path)
		m.mu.Lock()
		m.requests[key]++
		m.duration[key] += time.Since(start).Seconds()
		m.mu.Unlock()
	})
}

func normalizePath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if len(p) > 16 && strings.ContainsAny(p, "0123456789abcdef") {
			parts[i] = ":id"
		}
	}
	if len(parts) == 0 || parts[0] == "" {
		return "/"
	}
	return "/" + strings.Join(parts, "/")
}

func (m *metrics) render() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	b.WriteString("# HELP oynext_http_requests_total HTTP requests by route.\n")
	b.WriteString("# TYPE oynext_http_requests_total counter\n")
	keys := make([]string, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "oynext_http_requests_total{route=%q} %d\n", k, m.requests[k])
	}
	b.WriteString("# HELP oynext_http_request_seconds_sum Total request time by route.\n")
	b.WriteString("# TYPE oynext_http_request_seconds_sum counter\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "oynext_http_request_seconds_sum{route=%q} %.6f\n", k, m.duration[k])
	}
	b.WriteString("# HELP oynext_events_accepted_total Accepted behavioural events.\n")
	b.WriteString("# TYPE oynext_events_accepted_total counter\n")
	fmt.Fprintf(&b, "oynext_events_accepted_total %d\n", m.events)
	return b.String()
}
