package events

import (
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func newSeededState(t *testing.T) *model.State {
	t.Helper()
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st
	// Build a minimal tenant + consent + content without the full seed.
	state := &model.State{}
	*state = *mustState(st)
	state.Tenants["t1"] = model.Tenant{ID: "t1", Name: "T", Languages: []string{"kk", "ru", "en"}, RetentionDays: 30, CreatedAt: time.Now()}
	state.Consents[model.SubjectKey("t1", "u1")] = model.Consent{TenantID: "t1", SubjectID: "u1", Granted: true, Personalization: true, UpdatedAt: time.Now()}
	state.Contents["c1"] = model.Content{ID: "c1", TenantID: "t1", Type: model.ContentArticle, Title: "x", Lang: "kk", Topics: []string{"sport"}, Status: model.StatusActive, PublishedAt: time.Now()}
	state.Daily = map[string]model.DailyStat{}
	state.ExpBuckets = map[string]model.ExperimentBucket{}
	state.SeenEvents = map[string]int64{}
	state.Profiles = map[string]model.Profile{}
	return state
}

func mustState(s *store.Store) *model.State {
	var out *model.State
	_ = s.Read(func(st *model.State) error { out = st; return nil })
	return out
}

func TestProcessConsentRequired(t *testing.T) {
	st := newSeededState(t)
	ev := model.Event{EventID: "e1", TenantID: "t1", SubjectID: "anon", ContentID: "c1", Type: model.EventView, Lang: "kk", Timestamp: time.Now()}
	res := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if res.Accepted {
		t.Fatal("event without consent must be rejected")
	}
	if res.Reason != ReasonConsent {
		t.Fatalf("reason = %s, want %s", res.Reason, ReasonConsent)
	}
}

func TestProcessAcceptedAndDuplicate(t *testing.T) {
	st := newSeededState(t)
	ev := model.Event{EventID: "e2", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventView, Lang: "kk", Timestamp: time.Now()}
	res := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if !res.Accepted {
		t.Fatalf("expected accepted, got %s", res.Reason)
	}
	// second call with the same id is a duplicate.
	res2 := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if !res2.Accepted || !res2.Duplicate {
		t.Fatalf("expected duplicate, got accepted=%v duplicate=%v", res2.Accepted, res2.Duplicate)
	}
}

func TestProcessRateLimit(t *testing.T) {
	st := newSeededState(t)
	lim := NewLimiter(2)
	now := time.Now()
	for i := 0; i < 2; i++ {
		ev := model.Event{EventID: "", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventView, Lang: "kk", Timestamp: now}
		ev.EventID = "rl-" + itoa(i)
		r := Process(st, ev, lim, DefaultConfig(), now)
		if !r.Accepted {
			t.Fatalf("event %d rejected: %s", i, r.Reason)
		}
	}
	ev := model.Event{EventID: "rl-3", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventView, Lang: "kk", Timestamp: now}
	r := Process(st, ev, lim, DefaultConfig(), now)
	if r.Accepted || r.Reason != ReasonRateLimit {
		t.Fatalf("expected rate limit, got accepted=%v reason=%s", r.Accepted, r.Reason)
	}
}

func TestProcessUnknownContent(t *testing.T) {
	st := newSeededState(t)
	ev := model.Event{EventID: "e3", TenantID: "t1", SubjectID: "u1", ContentID: "missing", Type: model.EventView, Lang: "kk", Timestamp: time.Now()}
	res := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if res.Accepted || res.Reason != ReasonNoContent {
		t.Fatalf("expected no content, got accepted=%v reason=%s", res.Accepted, res.Reason)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
