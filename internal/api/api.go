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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/auth"
	"github.com/DaniellaDance/OyNextKZ/internal/events"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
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
	st          store.Backend
	limiter     *events.Limiter
	ipLimiters  map[string]*events.Limiter
	ipMu        sync.Mutex
	metrics     *metrics
	now         func() time.Time
	scorer      inference.Scorer
	modelWeight float64
	transcriber speech.Transcriber
	logger      *slog.Logger
}

// New builds a server. now is injectable for tests.
func New(st store.Backend, cfg Config) *Server {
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
		ipLimiters:  map[string]*events.Limiter{},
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
	mux.HandleFunc("GET /readyz", s.handleReady)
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

	return s.securityMiddleware(s.rateLimitMiddleware(s.metrics.instrument(mux)))
}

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

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	// Readiness: store must be reachable and seeded with at least one tenant.
	ready := true
	var tenants int
	if err := s.st.Read(func(st *model.State) error {
		tenants = len(st.Tenants)
		return nil
	}); err != nil {
		ready = false
	}
	if tenants == 0 {
		ready = false
	}
	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{"ready": ready, "tenants": tenants, "time": s.now().UTC()})
}

// securityMiddleware adds baseline security headers and permissive CORS for the
// demo. Production deployments should restrict origins via OYNEXT_CORS_ORIGINS.
func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		if origin := r.Header.Get("Origin"); origin != "" {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
			h.Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimitMiddleware applies a per-IP sliding window on top of the per-subject
// limiter, protecting the API from brute-force and flood traffic.
func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			ip = strings.SplitN(fwd, ",", 2)[0]
		}
		ip = strings.TrimSpace(ip)
		lim := s.ipLimiter(ip)
		if !lim.Allow(ip, s.now()) {
			writeJSON(w, http.StatusTooManyRequests, &apiError{Status: 429, Code: "rate_limited", Message: "too many requests from this client"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ipLimiter(ip string) *events.Limiter {
	s.ipMu.Lock()
	defer s.ipMu.Unlock()
	if l, ok := s.ipLimiters[ip]; ok {
		return l
	}
	l := events.NewLimiter(120)
	s.ipLimiters[ip] = l
	return l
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
