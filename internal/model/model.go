// Package model contains the shared domain types of the OyNext platform.
//
// The MVP keeps everything in a single JSON state file, but the types mirror the
// target physical schema (tenants, consents, content, events, rules, experiments)
// so that storage can be swapped for PostgreSQL/ClickHouse without API changes.
package model

import "time"

// Roles used by the bearer-token authorization layer.
const (
	RoleIngest   = "ingest"   // сборочный скрипт / виджет: только приём событий и рекомендации
	RoleReader   = "reader"   // клиентские приложения: рекомендации, события, согласия
	RoleEditor   = "editor"   // редакция: контент, разметка, правила
	RoleAnalyst  = "analyst"  // аналитик: отчёты, A/B-тесты
	RoleAdmin    = "admin"    // администратор издания
	RolePlatform = "platform" // администратор платформы (все издания)
)

// Content types.
const (
	ContentArticle = "article"
	ContentVideo   = "video"
	ContentAudio   = "audio"
)

// Content lifecycle / editorial review status.
const (
	StatusPending  = "pending_review"
	StatusActive   = "active"
	StatusRejected = "rejected"
)

// Event types accepted by POST /v1/events.
const (
	EventView     = "view"
	EventRead     = "read"
	EventComplete = "complete"
	EventClick    = "click"
	EventSearch   = "search"
)

// Editorial rule kinds.
const (
	RulePromote    = "promote"
	RuleExclude    = "exclude"
	RuleTopicLimit = "topic_limit"
)

// Experiments states.
const (
	ExperimentRunning = "running"
	ExperimentStopped = "stopped"
)

// Tenant is a media outlet (арендатор). All data is isolated by TenantID.
type Tenant struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Languages     []string  `json:"languages"`
	RetentionDays int       `json:"retention_days"`
	CreatedAt     time.Time `json:"created_at"`
}

// Token is a hashed-at-rest-in-production API key. The MVP stores tokens in the
// state file for demo purposes; see docs/PRIVACY.md for hardening notes.
type Token struct {
	Key         string `json:"key"`
	TenantID    string `json:"tenant_id"`
	Role        string `json:"role"`
	Description string `json:"description"`
}

// User is an authorised profile. Anonymous traffic uses SubjectID only.
type User struct {
	ID        string     `json:"id"`
	TenantID  string     `json:"tenant_id"`
	Lang      string     `json:"lang"`
	CreatedAt time.Time  `json:"created_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// Consent captures the GDPR/РК-style lawful basis for processing.
type Consent struct {
	TenantID        string    `json:"tenant_id"`
	SubjectID       string    `json:"subject_id"`
	Granted         bool      `json:"granted"`
	Personalization bool      `json:"personalization"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Content is a media item with the auto-markup produced by the content package.
type Content struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	URL         string    `json:"url"`
	Lang        string    `json:"lang"`
	Topics      []string  `json:"topics"`
	Tags        []string  `json:"tags"`
	Summary     string    `json:"summary"`
	Confidence  float64   `json:"confidence"`
	Status      string    `json:"status"`
	PublishedAt time.Time `json:"published_at"`
	CreatedAt   time.Time `json:"created_at"`
	ReviewedBy  string    `json:"reviewed_by,omitempty"`

	// Rolling engagement counters used for popularity scoring and analytics.
	Views     int64 `json:"views"`
	Reads     int64 `json:"reads"`
	Completes int64 `json:"completes"`
	Clicks    int64 `json:"clicks"`
}

// Event is the inbound behavioural event. Events are aggregated on ingest and
// only aggregate counters are persisted (see DailyStat).
type Event struct {
	EventID      string    `json:"event_id"`
	TenantID     string    `json:"tenant_id"`
	SubjectID    string    `json:"subject_id"`
	SessionID    string    `json:"session_id"`
	ContentID    string    `json:"content_id"`
	Type         string    `json:"type"`
	Lang         string    `json:"lang"`
	ExperimentID string    `json:"experiment_id"`
	Variant      string    `json:"variant"`
	Timestamp    time.Time `json:"timestamp"`
	Value        float64   `json:"value"` // dwell seconds / search result count
}

// Rule is an editorial override; editorial rules always win over the model.
type Rule struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenant_id"`
	Kind       string     `json:"kind"`
	ContentID  string     `json:"content_id,omitempty"`
	Topic      string     `json:"topic,omitempty"`
	Weight     float64    `json:"weight,omitempty"`
	Limit      int        `json:"limit,omitempty"`
	Priority   int        `json:"priority"`
	Active     bool       `json:"active"`
	ActiveFrom *time.Time `json:"active_from,omitempty"`
	ActiveTo   *time.Time `json:"active_to,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Experiment is an A/B test bound to one recommendation block.
type Experiment struct {
	ID        string             `json:"id"`
	TenantID  string             `json:"tenant_id"`
	Block     string             `json:"block"`
	Variants  []string           `json:"variants"`
	Split     map[string]float64 `json:"split"`
	Status    string             `json:"status"`
	Metric    string             `json:"metric"`
	CreatedAt time.Time          `json:"created_at"`
}

// Profile is the behavioural digest used for personalisation. It stores only
// aggregated affinities, never raw sensitive attributes.
type Profile struct {
	TenantID        string             `json:"tenant_id"`
	SubjectID       string             `json:"subject_id"`
	Lang            string             `json:"lang"`
	TopicAffinity   map[string]float64 `json:"topic_affinity"`
	TypeAffinity    map[string]float64 `json:"type_affinity"`
	ContentAffinity map[string]float64 `json:"content_affinity"`
	Recent          []string           `json:"recent"`
	EventCount      int64              `json:"event_count"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

// DailyStat is one (tenant, day, lang) analytics bucket.
type DailyStat struct {
	TenantID  string          `json:"tenant_id"`
	Day       string          `json:"day"`
	Lang      string          `json:"lang"`
	Events    int64           `json:"events"`
	Views     int64           `json:"views"`
	Reads     int64           `json:"reads"`
	Completes int64           `json:"completes"`
	Clicks    int64           `json:"clicks"`
	Searches  int64           `json:"searches"`
	Subjects  map[string]bool `json:"subjects"`
}

// ExperimentBucket aggregates one variant of one experiment.
type ExperimentBucket struct {
	ExperimentID string          `json:"experiment_id"`
	Variant      string          `json:"variant"`
	Exposures    int64           `json:"exposures"`
	Events       int64           `json:"events"`
	Clicks       int64           `json:"clicks"`
	Reads        int64           `json:"reads"`
	Completes    int64           `json:"completes"`
	Subjects     map[string]bool `json:"subjects"`
}

// State is the whole persisted database of the MVP.
type State struct {
	Version     int                          `json:"version"`
	Tenants     map[string]Tenant            `json:"tenants"`
	Tokens      map[string]Token             `json:"tokens"`
	Users       map[string]User              `json:"users"`
	Consents    map[string]Consent           `json:"consents"`
	Contents    map[string]Content           `json:"contents"`
	Profiles    map[string]Profile           `json:"profiles"`
	Rules       map[string]Rule              `json:"rules"`
	Experiments map[string]Experiment        `json:"experiments"`
	Daily       map[string]DailyStat         `json:"daily"`
	ExpBuckets  map[string]ExperimentBucket  `json:"experiment_buckets"`
	SeenEvents  map[string]int64             `json:"seen_events"`
}

// SubjectKey is the key of a consent/profile record.
func SubjectKey(tenantID, subjectID string) string { return tenantID + "|" + subjectID }

// DailyKey is the key of a daily analytics bucket.
func DailyKey(tenantID, day, lang string) string { return tenantID + "|" + day + "|" + lang }

// BucketKey is the key of an experiment variant bucket.
func BucketKey(experimentID, variant string) string { return experimentID + "|" + variant }

// ValidLang normalises and validates kk/ru/en.
func ValidLang(lang string) bool {
	switch lang {
	case "kk", "ru", "en":
		return true
	}
	return false
}
