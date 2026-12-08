// Package events validates, deduplicates and aggregates inbound behavioural
// events, updates content counters, experiment buckets and subject profiles.
package events

import (
	"sync"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/analytics"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/profile"
)

// Reason codes returned per event.
const (
	ReasonConsent     = "consent_required"
	ReasonUnknownType = "unknown_event_type"
	ReasonNoSubject   = "missing_subject_id"
	ReasonNoTenant    = "unknown_tenant"
	ReasonNoContent   = "unknown_content"
	ReasonRateLimit   = "rate_limited"
	ReasonSkew        = "timestamp_skewed"
	ReasonBadValue    = "invalid_value"
)

// Config tunes ingestion safeguards.
type Config struct {
	MaxPerMinute int
	MaxSkew      time.Duration
	DedupeWindow time.Duration
}

// DefaultConfig is used by the API.
func DefaultConfig() Config {
	return Config{
		MaxPerMinute: 240,
		MaxSkew:      24 * time.Hour,
		DedupeWindow: 6 * time.Hour,
	}
}

// Result is the per-event outcome.
type Result struct {
	EventID   string `json:"event_id"`
	Accepted  bool   `json:"accepted"`
	Duplicate bool   `json:"duplicate"`
	Antifraud bool   `json:"antifraud_flagged"`
	Reason    string `json:"reason,omitempty"`
}

// Limiter is an in-memory sliding-window rate limiter per subject. It is
// intentionally process-local: the target deployment uses Redis for this.
type Limiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
}

// NewLimiter builds a per-minute limiter.
func NewLimiter(maxPerMinute int) *Limiter {
	if maxPerMinute <= 0 {
		maxPerMinute = 240
	}
	return &Limiter{hits: map[string][]time.Time{}, max: maxPerMinute, window: time.Minute}
}

// Allow records a hit and reports whether the subject is under the limit.
func (l *Limiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	list := l.hits[key]
	trimmed := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			trimmed = append(trimmed, t)
		}
	}
	if len(trimmed) >= l.max {
		l.hits[key] = trimmed
		return false
	}
	l.hits[key] = append(trimmed, now)
	return true
}

// Process applies one event to the state. It never returns an error: rejections
// are reported in Result so a batch can partially succeed.
func Process(st *model.State, ev model.Event, lim *Limiter, cfg Config, now time.Time) Result {
	res := Result{EventID: ev.EventID}
	if cfg.DedupeWindow == 0 {
		cfg = DefaultConfig()
	}
	if _, ok := st.Tenants[ev.TenantID]; !ok {
		res.Reason = ReasonNoTenant
		return res
	}
	if ev.SubjectID == "" {
		res.Reason = ReasonNoSubject
		return res
	}
	if !validType(ev.Type) {
		res.Reason = ReasonUnknownType
		return res
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = now
	}
	// Consent is the lawful basis: no consent, no processing.
	consent, ok := st.Consents[model.SubjectKey(ev.TenantID, ev.SubjectID)]
	if !ok || !consent.Granted {
		res.Reason = ReasonConsent
		return res
	}
	if ev.Value < 0 {
		res.Reason = ReasonBadValue
		return res
	}
	skew := now.Sub(ev.Timestamp)
	if skew < 0 {
		skew = -skew
	}
	if skew > cfg.MaxSkew {
		res.Reason = ReasonSkew
		return res
	}
	// Deduplicate retries from the client SDK.
	if ev.EventID != "" {
		if seenAt, ok := st.SeenEvents[ev.EventID]; ok {
			if now.Sub(time.Unix(0, seenAt)) < cfg.DedupeWindow {
				res.Accepted = true
				res.Duplicate = true
				return res
			}
		}
	}
	key := ev.TenantID + "|" + ev.SubjectID
	if lim != nil && !lim.Allow(key, now) {
		res.Reason = ReasonRateLimit
		res.Antifraud = true
		return res
	}

	var content *model.Content
	if ev.Type != model.EventSearch {
		c, ok := st.Contents[ev.ContentID]
		if !ok || c.TenantID != ev.TenantID {
			res.Reason = ReasonNoContent
			return res
		}
		content = &c
	}
	if content != nil {
		updated := *content
		switch ev.Type {
		case model.EventView:
			updated.Views++
		case model.EventRead:
			updated.Reads++
		case model.EventComplete:
			updated.Completes++
		case model.EventClick:
			updated.Clicks++
		}
		st.Contents[updated.ID] = updated
	}

	lang := ev.Lang
	if !model.ValidLang(lang) && content != nil {
		lang = content.Lang
	}
	if !model.ValidLang(lang) {
		lang = "ru"
	}
	ev.Lang = lang

	// Aggregate analytics.
	day := now.UTC().Format("2006-01-02")
	dailyKey := model.DailyKey(ev.TenantID, day, lang)
	daily, ok := st.Daily[dailyKey]
	if !ok {
		daily = model.DailyStat{TenantID: ev.TenantID, Day: day, Lang: lang, Subjects: map[string]bool{}}
	}
	if daily.Subjects == nil {
		daily.Subjects = map[string]bool{}
	}
	daily.Events++
	switch ev.Type {
	case model.EventView:
		daily.Views++
	case model.EventRead:
		daily.Reads++
	case model.EventComplete:
		daily.Completes++
	case model.EventClick:
		daily.Clicks++
	case model.EventSearch:
		daily.Searches++
	}
	daily.Subjects[ev.SubjectID] = true
	st.Daily[dailyKey] = daily

	if ev.ExperimentID != "" && ev.Variant != "" {
		analytics.AddVariantStats(st, ev.ExperimentID, ev.Variant, ev.SubjectID, analytics.VariantDelta{
			Events:    1,
			Clicks:    boolToInt(ev.Type == model.EventClick),
			Reads:     boolToInt(ev.Type == model.EventRead || ev.Type == model.EventComplete),
			Completes: boolToInt(ev.Type == model.EventComplete),
		})
	}

	// Profile is only updated with explicit personalisation consent.
	if consent.Personalization {
		profile.Apply(st, ev, content)
	}

	if ev.EventID != "" {
		st.SeenEvents[ev.EventID] = now.UnixNano()
		if len(st.SeenEvents) > 200000 {
			pruneSeen(st, now, cfg.DedupeWindow)
		}
	}
	res.Accepted = true
	return res
}

// PruneSeenEvents drops dedupe entries older than the window.
func PruneSeenEvents(st *model.State, now time.Time) {
	pruneSeen(st, now, DefaultConfig().DedupeWindow)
}

func pruneSeen(st *model.State, now time.Time, window time.Duration) {
	cutoff := now.Add(-window).UnixNano()
	for id, at := range st.SeenEvents {
		if at < cutoff {
			delete(st.SeenEvents, id)
		}
	}
}

func validType(t string) bool {
	switch t {
	case model.EventView, model.EventRead, model.EventComplete, model.EventClick, model.EventSearch:
		return true
	}
	return false
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
