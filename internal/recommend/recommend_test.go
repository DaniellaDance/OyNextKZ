package recommend

import (
	"context"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func demoState(t *testing.T) *model.State {
	t.Helper()
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Ensure(st); err != nil {
		t.Fatal(err)
	}
	var state *model.State
	if err := st.Read(func(s *model.State) error { state = s; return nil }); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestRecommendExcludesContent(t *testing.T) {
	st := demoState(t)
	st.Rules["r1"] = model.Rule{ID: "r1", TenantID: seed.TenantID, Kind: model.RuleExclude, ContentID: "cnt_demo_1", Active: true, CreatedAt: time.Now()}
	resp := Generate(context.Background(), st, Request{TenantID: seed.TenantID, SubjectID: "u", Lang: "kk", Block: "no_exp", Limit: 5}, time.Now(), Options{})
	for _, it := range resp.Items {
		if it.ContentID == "cnt_demo_1" {
			t.Fatal("excluded content leaked into recommendations")
		}
	}
}

func TestRecommendPersonalizedSport(t *testing.T) {
	st := demoState(t)
	// Remove the demo promote rule to make the assertion stable.
	delete(st.Rules, "rule_demo_promote")
	key := model.SubjectKey(seed.TenantID, "sport-reader")
	st.Consents[key] = model.Consent{TenantID: seed.TenantID, SubjectID: "sport-reader", Granted: true, Personalization: true, UpdatedAt: time.Now()}
	st.Profiles[key] = model.Profile{
		TenantID: seed.TenantID, SubjectID: "sport-reader", Lang: "kk",
		TopicAffinity: map[string]float64{"sport": 1.0},
		TypeAffinity:  map[string]float64{}, ContentAffinity: map[string]float64{},
		EventCount:    5, UpdatedAt: time.Now(),
	}
	resp := Generate(context.Background(), st, Request{TenantID: seed.TenantID, SubjectID: "sport-reader", Lang: "kk", Block: "no_exp", Limit: 3}, time.Now(), Options{})
	if !resp.Personalized {
		t.Fatal("expected personalized response")
	}
	if len(resp.Items) == 0 {
		t.Fatal("expected items")
	}
	if resp.Items[0].ContentID != "cnt_demo_2" {
		t.Fatalf("top item = %s, want cnt_demo_2 (sport, kk)", resp.Items[0].ContentID)
	}
}

func TestRecommendDiversityCap(t *testing.T) {
	st := demoState(t)
	delete(st.Rules, "rule_demo_promote")
	// Topic limit: at most one sport item.
	st.Rules["sportcap"] = model.Rule{ID: "sportcap", TenantID: seed.TenantID, Kind: model.RuleTopicLimit, Topic: "sport", Limit: 1, Active: true, CreatedAt: time.Now()}
	resp := Generate(context.Background(), st, Request{TenantID: seed.TenantID, SubjectID: "anon", Lang: "ru", Block: "no_exp", Limit: 10}, time.Now(), Options{})
	sport := 0
	for _, it := range resp.Items {
		for _, tp := range it.Topics {
			if tp == "sport" {
				sport++
			}
		}
	}
	if sport > 1 {
		t.Fatalf("sport items = %d, want <= 1", sport)
	}
}

func TestRecommendFallbackEmpty(t *testing.T) {
	st := demoState(t)
	// Exclude every active content item.
	for id := range st.Contents {
		st.Rules["ex-"+id] = model.Rule{ID: "ex-" + id, TenantID: seed.TenantID, Kind: model.RuleExclude, ContentID: id, Active: true, CreatedAt: time.Now()}
	}
	resp := Generate(context.Background(), st, Request{TenantID: seed.TenantID, SubjectID: "anon", Lang: "ru", Block: "no_exp", Limit: 5}, time.Now(), Options{})
	if !resp.Fallback {
		t.Fatal("expected fallback")
	}
}

func TestSearchReturnsResults(t *testing.T) {
	st := demoState(t)
	items := Search(st, seed.TenantID, "футбол", "ru", 5)
	if len(items) == 0 {
		t.Fatal("expected search results for 'футбол'")
	}
}

func TestRecommendModelBlend(t *testing.T) {
	st := demoState(t)
	delete(st.Rules, "rule_demo_promote")
	resp := Generate(context.Background(), st, Request{TenantID: seed.TenantID, SubjectID: "anon", Lang: "ru", Block: "no_exp", Limit: 3}, time.Now(), Options{Scorer: inference.Heuristic(), ModelWeight: 0.5})
	if !resp.ModelUsed {
		t.Fatal("expected model_used=true")
	}
	if resp.ModelName == "" {
		t.Fatal("expected model name")
	}
}
