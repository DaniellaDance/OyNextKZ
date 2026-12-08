package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

type harness struct {
	t   *testing.T
	srv *httptest.Server
}

func newHarness(t *testing.T) *harness {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Ensure(st); err != nil {
		t.Fatal(err)
	}
	s := New(st, Config{})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &harness{t: t, srv: srv}
}

func (h *harness) do(method, path, token string, body any) (int, map[string]any) {
	var buf io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		buf = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, buf)
	if err != nil {
		h.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestHealthAndAuth(t *testing.T) {
	h := newHarness(t)
	code, _ := h.do("GET", "/healthz", "", nil)
	if code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", code)
	}
	code, _ = h.do("POST", "/v1/privacy/consent", "", map[string]any{"subject_id": "x", "granted": true})
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", code)
	}
}

func TestEventFlowAndRecommendations(t *testing.T) {
	h := newHarness(t)
	// consent
	code, _ := h.do("POST", "/v1/privacy/consent", seed.ReaderToken, map[string]any{"subject_id": "u1", "granted": true, "personalization": true})
	if code != http.StatusOK {
		t.Fatalf("consent = %d", code)
	}
	// ingest one event
	code, out := h.do("POST", "/v1/events", seed.ReaderToken, map[string]any{"events": []map[string]any{{
		"event_id": "ev-1", "subject_id": "u1", "content_id": "cnt_demo_5", "type": "read", "lang": "ru", "value": 90,
	}}})
	if code != http.StatusAccepted {
		t.Fatalf("events = %d", code)
	}
	if int(out["accepted"].(float64)) != 1 {
		t.Fatalf("accepted = %v", out["accepted"])
	}
	// recommendations
	code, out = h.do("POST", "/v1/recommendations", seed.ReaderToken, map[string]any{"subject_id": "u1", "lang": "ru", "block": "home_top", "limit": 5})
	if code != http.StatusOK {
		t.Fatalf("recommendations = %d", code)
	}
	items, _ := out["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected recommendation items")
	}
	it := items[0].(map[string]any)
	if it["reason"].(string) == "" {
		t.Fatal("expected non-empty reason")
	}
	if out["variant"] == nil || out["variant"].(string) == "" {
		t.Fatal("expected experiment variant")
	}
}

func TestConsentRequiredForEvents(t *testing.T) {
	h := newHarness(t)
	code, out := h.do("POST", "/v1/events", seed.ReaderToken, map[string]any{"events": []map[string]any{{
		"event_id": "ev-x", "subject_id": "nobody", "content_id": "cnt_demo_1", "type": "view", "lang": "kk",
	}}})
	if code != http.StatusAccepted {
		t.Fatalf("events = %d", code)
	}
	results, _ := out["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results = %v", results)
	}
	r := results[0].(map[string]any)
	if r["accepted"].(bool) {
		t.Fatal("event without consent must be rejected")
	}
	if r["reason"].(string) != "consent_required" {
		t.Fatalf("reason = %v", r["reason"])
	}
}

func TestRoleIsolation(t *testing.T) {
	h := newHarness(t)
	code, _ := h.do("POST", "/v1/content/ingest", seed.AnalystToken, map[string]any{"title": "x", "body": "y", "lang": "ru"})
	if code != http.StatusForbidden {
		t.Fatalf("analyst content ingest = %d, want 403", code)
	}
	code, _ = h.do("POST", "/v1/content/ingest", seed.EditorToken, map[string]any{"title": "Новый материал", "body": "Текст статьи о спорте и футболе.", "lang": "ru"})
	if code != http.StatusCreated {
		t.Fatalf("editor content ingest = %d, want 201", code)
	}
}

func TestAnalyticsOverview(t *testing.T) {
	h := newHarness(t)
	_, _ = h.do("POST", "/v1/privacy/consent", seed.ReaderToken, map[string]any{"subject_id": "u2", "granted": true, "personalization": true})
	_, _ = h.do("POST", "/v1/events", seed.ReaderToken, map[string]any{"events": []map[string]any{{
		"event_id": "ev-2", "subject_id": "u2", "content_id": "cnt_demo_4", "type": "view", "lang": "ru",
	}}})
	code, out := h.do("GET", "/v1/analytics/overview", seed.AnalystToken, nil)
	if code != http.StatusOK {
		t.Fatalf("overview = %d", code)
	}
	if int(out["events"].(float64)) < 1 {
		t.Fatalf("events = %v", out["events"])
	}
}

func TestPrivacyDelete(t *testing.T) {
	h := newHarness(t)
	_, _ = h.do("POST", "/v1/privacy/consent", seed.ReaderToken, map[string]any{"subject_id": "u3", "granted": true, "personalization": true})
	code, out := h.do("POST", "/v1/privacy/delete", seed.ReaderToken, map[string]any{"subject_id": "u3"})
	if code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if int(out["deleted_consents"].(float64)) != 1 {
		t.Fatalf("deleted_consents = %v", out["deleted_consents"])
	}
}

func TestSearchEndpoint(t *testing.T) {
	h := newHarness(t)
	code, out := h.do("POST", "/v1/search", seed.ReaderToken, map[string]any{"query": "футбол", "lang": "ru", "limit": 3})
	if code != http.StatusOK {
		t.Fatalf("search = %d", code)
	}
	items, _ := out["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected search results")
	}
}

func TestSpeechUnavailable(t *testing.T) {
	h := newHarness(t)
	req, _ := http.NewRequest("POST", h.srv.URL+"/v1/speech/query?lang=kk", bytes.NewReader([]byte("not-a-wav")))
	req.Header.Set("Authorization", "Bearer "+seed.ReaderToken)
	req.Header.Set("Content-Type", "audio/wav")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("speech = %d, want 503", res.StatusCode)
	}
}
