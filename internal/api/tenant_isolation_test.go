package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

// newTwoTenantHarness builds a server seeded with two tenants: the default
// demo-media tenant (from seed) and "other-media", each with its own reader
// (and supporting editor/analyst) keys and one piece of content + a profile.
func newTwoTenantHarness(t *testing.T) (*httptest.Server, map[string]string) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Ensure(st); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(s *model.State) error {
		s.Tenants["other-media"] = model.Tenant{ID: "other-media", Name: "Other Media"}
		s.Tokens["other-reader-key"] = model.Token{Key: "other-reader-key", TenantID: "other-media", Role: model.RoleReader, Description: "other reader"}
		s.Tokens["other-editor-key"] = model.Token{Key: "other-editor-key", TenantID: "other-media", Role: model.RoleEditor, Description: "other editor"}
		s.Tokens["other-analyst-key"] = model.Token{Key: "other-analyst-key", TenantID: "other-media", Role: model.RoleAnalyst, Description: "other analyst"}
		s.Contents["cnt_other_1"] = model.Content{ID: "cnt_other_1", TenantID: "other-media", Type: model.ContentArticle, Title: "Other secret article", Lang: "ru", Status: model.StatusActive, PublishedAt: time.Now()}
		s.Profiles[model.SubjectKey("other-media", "secret-user")] = model.Profile{TenantID: "other-media", SubjectID: "secret-user", EventCount: 99, TopicAffinity: map[string]float64{}}
		// daily stat for other tenant
		today := time.Now().UTC().Format("2006-01-02")
		s.Daily["other-media|"+today+"|ru"] = model.DailyStat{TenantID: "other-media", Day: today, Lang: "ru", Events: 7, Subjects: map[string]bool{"secret-user": true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	srv := New(st, Config{})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	tokens := map[string]string{
		"demoReader":  seed.ReaderToken,
		"demoEditor":  seed.EditorToken,
		"demoAnalyst": seed.AnalystToken,
		"otherReader":  "other-reader-key",
		"otherEditor":  "other-editor-key",
		"otherAnalyst": "other-analyst-key",
	}
	return ts, tokens
}

func doReq(t *testing.T, srv *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestTenantIsolationContent(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	// other reader cannot list content (role) -> 403
	code, _ := doReq(t, srv, "GET", "/v1/content", tok["otherReader"], nil)
	if code != http.StatusForbidden {
		t.Fatalf("other reader content list = %d, want 403", code)
	}
	// demo editor sees demo content but not other content
	code, out := doReq(t, srv, "GET", "/v1/content", tok["demoEditor"], nil)
	if code != http.StatusOK {
		t.Fatalf("demo editor content list = %d", code)
	}
	items, _ := out["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if m["id"] == "cnt_other_1" {
			t.Fatal("demo editor saw other-tenant content")
		}
	}
	// other editor sees other content but not demo content
	code, out = doReq(t, srv, "GET", "/v1/content", tok["otherEditor"], nil)
	if code != http.StatusOK {
		t.Fatalf("other editor content list = %d", code)
	}
	items, _ = out["items"].([]any)
	sawOther := false
	for _, it := range items {
		m := it.(map[string]any)
		if m["id"] == "cnt_demo_1" {
			t.Fatal("other editor saw demo-tenant content")
		}
		if m["id"] == "cnt_other_1" {
			sawOther = true
		}
	}
	if !sawOther {
		t.Fatal("other editor did not see own content")
	}
}

func TestTenantIsolationSearch(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	// demo reader searching should not return other-tenant content
	code, out := doReq(t, srv, "POST", "/v1/search", tok["demoReader"], map[string]any{"query": "secret", "lang": "ru", "limit": 10})
	if code != http.StatusOK {
		t.Fatalf("search = %d", code)
	}
	items, _ := out["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if m["title"] == "Other secret article" {
			t.Fatal("demo reader search returned other-tenant content")
		}
	}
	// other reader searching returns own content
	code, out = doReq(t, srv, "POST", "/v1/search", tok["otherReader"], map[string]any{"query": "secret", "lang": "ru", "limit": 10})
	if code != http.StatusOK {
		t.Fatalf("search = %d", code)
	}
	items, _ = out["items"].([]any)
	if len(items) == 0 {
		t.Fatal("other reader did not find own content")
	}
}

func TestTenantIsolationRecommendations(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	code, out := doReq(t, srv, "POST", "/v1/recommendations", tok["demoReader"], map[string]any{"subject_id": "u1", "lang": "ru", "block": "home_top", "limit": 5})
	if code != http.StatusOK {
		t.Fatalf("recs = %d", code)
	}
	items, _ := out["items"].([]any)
	for _, it := range items {
		// content ids from other tenant should not appear
		m := it.(map[string]any)
		if cid, _ := m["content_id"].(string); cid == "cnt_other_1" {
			t.Fatal("demo reader recommendations included other-tenant content")
		}
	}
	// other reader recommendations should not include demo content
	code, out = doReq(t, srv, "POST", "/v1/recommendations", tok["otherReader"], map[string]any{"subject_id": "secret-user", "lang": "ru", "block": "home_top", "limit": 5})
	if code != http.StatusOK {
		t.Fatalf("recs = %d", code)
	}
	items, _ = out["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if cid, _ := m["content_id"].(string); cid != "" && cid[:7] == "cnt_dem" {
			t.Fatal("other reader recommendations included demo-tenant content")
		}
	}
}

func TestTenantIsolationConsent(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	// demo reader asks about other tenant's subject -> no profile
	code, out := doReq(t, srv, "GET", "/v1/privacy/consent?subject_id=secret-user", tok["demoReader"], nil)
	if code != http.StatusOK {
		t.Fatalf("consent = %d", code)
	}
	if out["has_profile"].(bool) {
		t.Fatal("demo reader saw other-tenant profile via consent")
	}
	// other reader asks about demo tenant's subject -> no profile
	code, out = doReq(t, srv, "GET", "/v1/privacy/consent?subject_id=u1", tok["otherReader"], nil)
	if code != http.StatusOK {
		t.Fatalf("consent = %d", code)
	}
	if out["has_profile"].(bool) {
		t.Fatal("other reader saw demo-tenant profile via consent")
	}
	// other reader sees own profile
	code, out = doReq(t, srv, "GET", "/v1/privacy/consent?subject_id=secret-user", tok["otherReader"], nil)
	if code != http.StatusOK {
		t.Fatalf("consent = %d", code)
	}
	if !out["has_profile"].(bool) {
		t.Fatal("other reader did not see own profile")
	}
}

func TestTenantIsolationAnalytics(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	// other analyst overview should not reflect demo tenant data
	code, out := doReq(t, srv, "GET", "/v1/analytics/overview", tok["otherAnalyst"], nil)
	if code != http.StatusOK {
		t.Fatalf("overview = %d", code)
	}
	if int(out["events"].(float64)) != 7 {
		t.Fatalf("other analyst events = %v, want 7 (own tenant only)", out["events"])
	}
	// top content should not include demo content
	tc, _ := out["top_content"].([]any)
	for _, it := range tc {
		m := it.(map[string]any)
		if m["content_id"].(string)[:7] == "cnt_dem" {
			t.Fatal("other analyst overview included demo-tenant content")
		}
	}
	// demo analyst overview should not include other content
	code, out = doReq(t, srv, "GET", "/v1/analytics/overview", tok["demoAnalyst"], nil)
	if code != http.StatusOK {
		t.Fatalf("overview = %d", code)
	}
	tc, _ = out["top_content"].([]any)
	for _, it := range tc {
		m := it.(map[string]any)
		if m["content_id"].(string) == "cnt_other_1" {
			t.Fatal("demo analyst overview included other-tenant content")
		}
	}
}

func TestTenantIsolationTenantOverride(t *testing.T) {
	srv, tok := newTwoTenantHarness(t)
	// a non-platform reader attempting ?tenant_id=other-media is rejected
	code, _ := doReq(t, srv, "GET", "/v1/analytics/overview?tenant_id=other-media", tok["demoAnalyst"], nil)
	// demoAnalyst is analyst for demo tenant; requesting other tenant -> tenant_mismatch 403
	if code != http.StatusForbidden {
		t.Fatalf("cross-tenant override = %d, want 403", code)
	}
	// reader attempting override on events via query (events ignores query, uses token) -> still 200 but scoped
	_ = srv
	_ = tok
}
