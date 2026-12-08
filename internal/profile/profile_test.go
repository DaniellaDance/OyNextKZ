package profile

import (
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func newState() *model.State {
	return &model.State{
		Tenants:     map[string]model.Tenant{"t1": {ID: "t1"}},
		Consents:    map[string]model.Consent{},
		Contents:    map[string]model.Content{},
		Profiles:    map[string]model.Profile{},
		Rules:       map[string]model.Rule{},
		Experiments: map[string]model.Experiment{},
		Daily:       map[string]model.DailyStat{},
		Tokens:      map[string]model.Token{},
		Users:       map[string]model.User{},
	}
}

func article() *model.Content {
	return &model.Content{ID: "c1", TenantID: "t1", Type: model.ContentArticle, Lang: "kk", Topics: []string{"sport", "society"}}
}

func TestApplyCreatesProfile(t *testing.T) {
	st := newState()
	now := time.Now().UTC()
	Apply(st, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventView, Lang: "kk", Timestamp: now}, article())

	p, ok := st.Profiles[model.SubjectKey("t1", "u1")]
	if !ok {
		t.Fatal("Apply did not create a profile")
	}
	if p.EventCount != 1 {
		t.Errorf("EventCount = %d, want 1", p.EventCount)
	}
	if p.Lang != "kk" {
		t.Errorf("Lang = %q, want kk", p.Lang)
	}
	if p.TopicAffinity["sport"] <= 0 {
		t.Errorf("topic affinity not raised: %v", p.TopicAffinity)
	}
	if p.TypeAffinity[model.ContentArticle] <= 0 {
		t.Errorf("type affinity not raised: %v", p.TypeAffinity)
	}
	if len(p.Recent) != 1 || p.Recent[0] != "c1" {
		t.Errorf("Recent = %v, want [c1]", p.Recent)
	}
	if !p.UpdatedAt.Equal(now) {
		t.Errorf("UpdatedAt = %v, want %v", p.UpdatedAt, now)
	}
}

func TestApplyClampsAffinity(t *testing.T) {
	st := newState()
	now := time.Now().UTC()
	for i := 0; i < 500; i++ {
		Apply(st, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventComplete, Lang: "kk", Timestamp: now}, article())
	}
	p := st.Profiles[model.SubjectKey("t1", "u1")]
	for topic, v := range p.TopicAffinity {
		if v < 0 || v > 1 {
			t.Errorf("topic %q affinity = %v, want in [0,1]", topic, v)
		}
	}
	if v := p.TypeAffinity[model.ContentArticle]; v < 0 || v > 1 {
		t.Errorf("type affinity = %v, want in [0,1]", v)
	}
	if v := p.ContentAffinity["c1"]; v < 0 || v > 1 {
		t.Errorf("content affinity = %v, want in [0,1]", v)
	}
}

func TestApplyDwellTimeStrengthensRead(t *testing.T) {
	short := newState()
	long := newState()
	now := time.Now().UTC()
	Apply(short, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventRead, Lang: "kk", Value: 0, Timestamp: now}, article())
	Apply(long, model.Event{TenantID: "t1", SubjectID: "u2", Type: model.EventRead, Lang: "kk", Value: 300, Timestamp: now}, article())
	a := short.Profiles[model.SubjectKey("t1", "u1")].TopicAffinity["sport"]
	b := long.Profiles[model.SubjectKey("t1", "u2")].TopicAffinity["sport"]
	if b <= a {
		t.Fatalf("long read affinity = %v, short read affinity = %v; the long read should weigh more", b, a)
	}
}

func TestApplyKeepsRecentUniqueAndBounded(t *testing.T) {
	st := newState()
	now := time.Now().UTC()
	for i := 0; i < 30; i++ {
		c := &model.Content{ID: "c" + string(rune('a'+i%26)), Type: model.ContentArticle, Lang: "ru"}
		Apply(st, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventView, Lang: "ru", Timestamp: now}, c)
	}
	p := st.Profiles[model.SubjectKey("t1", "u1")]
	if len(p.Recent) > maxRecent {
		t.Fatalf("Recent length = %d, want <= %d", len(p.Recent), maxRecent)
	}
	seen := map[string]bool{}
	for _, id := range p.Recent {
		if seen[id] {
			t.Fatalf("duplicate id %q in Recent", id)
		}
		seen[id] = true
	}
}

func TestApplyWithoutContentStillCounts(t *testing.T) {
	st := newState()
	Apply(st, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventSearch, Lang: "ru", Timestamp: time.Now()}, nil)
	p, ok := st.Profiles[model.SubjectKey("t1", "u1")]
	if !ok {
		t.Fatal("search event did not create a profile")
	}
	if p.EventCount != 1 || p.Lang != "ru" || len(p.Recent) != 0 {
		t.Fatalf("profile = %+v", p)
	}
}

func TestMergeMovesAnonymousProfile(t *testing.T) {
	st := newState()
	now := time.Now().UTC()
	Apply(st, model.Event{TenantID: "t1", SubjectID: "anon", Type: model.EventRead, Lang: "kk", Timestamp: now}, article())
	st.Consents[model.SubjectKey("t1", "anon")] = model.Consent{TenantID: "t1", SubjectID: "anon", Granted: true}

	merged, ok := Merge(st, "t1", "anon", "user")
	if !ok {
		t.Fatal("Merge reported no merge")
	}
	if merged.EventCount != 1 {
		t.Errorf("merged EventCount = %d, want 1", merged.EventCount)
	}
	if _, exists := st.Profiles[model.SubjectKey("t1", "anon")]; exists {
		t.Error("anonymous profile still exists after Merge")
	}
	if _, exists := st.Consents[model.SubjectKey("t1", "anon")]; exists {
		t.Error("anonymous consent still exists after Merge")
	}
	if _, exists := st.Profiles[model.SubjectKey("t1", "user")]; !exists {
		t.Error("merged profile not stored under the user id")
	}
}

func TestMergeSumsExistingProfile(t *testing.T) {
	st := newState()
	now := time.Now().UTC()
	Apply(st, model.Event{TenantID: "t1", SubjectID: "anon", Type: model.EventView, Lang: "ru", Timestamp: now}, article())
	Apply(st, model.Event{TenantID: "t1", SubjectID: "user", Type: model.EventView, Lang: "ru", Timestamp: now}, article())

	merged, ok := Merge(st, "t1", "anon", "user")
	if !ok {
		t.Fatal("Merge reported no merge")
	}
	if merged.EventCount != 2 {
		t.Errorf("EventCount = %d, want 2", merged.EventCount)
	}
	if merged.TopicAffinity["sport"] <= 0 {
		t.Errorf("topic affinity lost in Merge: %v", merged.TopicAffinity)
	}
}

func TestMergeRejectsInvalidInput(t *testing.T) {
	st := newState()
	for _, c := range [][2]string{{"", "user"}, {"anon", ""}, {"same", "same"}} {
		if _, ok := Merge(st, "t1", c[0], c[1]); ok {
			t.Errorf("Merge(%q, %q) reported a merge", c[0], c[1])
		}
	}
	if _, ok := Merge(st, "t1", "missing", "user"); ok {
		t.Error("Merge reported a merge for a missing anonymous profile")
	}
}

func TestDelete(t *testing.T) {
	st := newState()
	Apply(st, model.Event{TenantID: "t1", SubjectID: "u1", Type: model.EventView, Lang: "ru", Timestamp: time.Now()}, nil)
	if !Delete(st, "t1", "u1") {
		t.Fatal("Delete reported false for an existing profile")
	}
	if Delete(st, "t1", "u1") {
		t.Fatal("Delete reported true for a missing profile")
	}
}
