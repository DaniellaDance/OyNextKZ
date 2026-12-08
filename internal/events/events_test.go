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

func TestProcessSearchNeedsNoContent(t *testing.T) {
	st := newSeededState(t)
	ev := model.Event{EventID: "s1", TenantID: "t1", SubjectID: "u1", Type: model.EventSearch, Lang: "kk", Value: 5, Timestamp: time.Now()}
	res := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if !res.Accepted {
		t.Fatalf("search event rejected: %s", res.Reason)
	}
	d := st.Daily[model.DailyKey("t1", time.Now().UTC().Format("2006-01-02"), "kk")]
	if d.Searches != 1 || d.Events != 1 {
		t.Errorf("daily = %+v, want one search", d)
	}
}

func TestProcessSkipsProfileWithoutPersonalization(t *testing.T) {
	st := newSeededState(t)
	st.Consents[model.SubjectKey("t1", "u1")] = model.Consent{TenantID: "t1", SubjectID: "u1", Granted: true, Personalization: false}
	ev := model.Event{EventID: "n1", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventRead, Lang: "kk", Timestamp: time.Now()}
	res := Process(st, ev, NewLimiter(100), DefaultConfig(), time.Now())
	if !res.Accepted {
		t.Fatalf("event rejected: %s", res.Reason)
	}
	if _, ok := st.Profiles[model.SubjectKey("t1", "u1")]; ok {
		t.Fatal("profile was updated without personalisation consent")
	}
}

func TestProcessRejectsBadValueAndSkew(t *testing.T) {
	st := newSeededState(t)
	now := time.Now()
	bad := model.Event{EventID: "b1", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventRead, Lang: "kk", Value: -1, Timestamp: now}
	if res := Process(st, bad, NewLimiter(100), DefaultConfig(), now); res.Reason != ReasonBadValue {
		t.Fatalf("negative value reason = %q, want %q", res.Reason, ReasonBadValue)
	}
	old := model.Event{EventID: "b2", TenantID: "t1", SubjectID: "u1", ContentID: "c1", Type: model.EventView, Lang: "kk", Timestamp: now.Add(-48 * time.Hour)}
	if res := Process(st, old, NewLimiter(100), DefaultConfig(), now); res.Reason != ReasonSkew {
		t.Fatalf("skewed timestamp reason = %q, want %q", res.Reason, ReasonSkew)
	}
}

func TestProcessRejectsUnknownTenantAndType(t *testing.T) {
	st := newSeededState(t)
	now := time.Now()
	noTenant := model.Event{EventID: "x1", TenantID: "nope", SubjectID: "u1", Type: model.EventView, Timestamp: now}
	if res := Process(st, noTenant, NewLimiter(100), DefaultConfig(), now); res.Reason != ReasonNoTenant {
		t.Errorf("unknown tenant reason = %q, want %q", res.Reason, ReasonNoTenant)
	}
	noType := model.Event{EventID: "x2", TenantID: "t1", SubjectID: "u1", Type: "share", Timestamp: now}
	if res := Process(st, noType, NewLimiter(100), DefaultConfig(), now); res.Reason != ReasonUnknownType {
		t.Errorf("unknown type reason = %q, want %q", res.Reason, ReasonUnknownType)
	}
	noSubject := model.Event{EventID: "x3", TenantID: "t1", Type: model.EventView, Timestamp: now}
	if res := Process(st, noSubject, NewLimiter(100), DefaultConfig(), now); res.Reason != ReasonNoSubject {
		t.Errorf("missing subject reason = %q, want %q", res.Reason, ReasonNoSubject)
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	lim := NewLimiter(1)
	now := time.Now()
	if !lim.Allow("k", now) {
		t.Fatal("first request was limited")
	}
	if lim.Allow("k", now) {
		t.Fatal("second request in the same minute was allowed")
	}
	if !lim.Allow("k", now.Add(61*time.Second)) {
		t.Fatal("request after the window was limited")
	}
	if !lim.Allow("other", now) {
		t.Fatal("a different subject shares the window")
	}
}

func TestPruneSeenEvents(t *testing.T) {
	st := newSeededState(t)
	now := time.Now()
	st.SeenEvents["old"] = now.Add(-7 * time.Hour).UnixNano()
	st.SeenEvents["new"] = now.UnixNano()
	PruneSeenEvents(st, now)
	if _, ok := st.SeenEvents["old"]; ok {
		t.Error("PruneSeenEvents kept an old entry")
	}
	if _, ok := st.SeenEvents["new"]; !ok {
		t.Error("PruneSeenEvents dropped a fresh entry")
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
