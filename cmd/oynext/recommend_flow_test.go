package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/seed"
)

// This test runs the whole loop over HTTP on the real binary with the demo
// keys: a reader grants consent, sends events and the next recommendation
// response must reflect them.

// recResponse is the part of /v1/recommendations the loop test looks at.
type recResponse struct {
	Personalized bool `json:"personalized"`
	Items        []struct {
		ContentID string  `json:"content_id"`
		Score     float64 `json:"score"`
		Reason    string  `json:"reason"`
		Source    string  `json:"source"`
	} `json:"items"`
}

func recommend(t *testing.T, base, subject, block string, limit int) recResponse {
	t.Helper()
	code, _, payload := do(t, "POST", base+"/v1/recommendations", seed.ReaderToken, map[string]any{
		"subject_id": subject,
		"lang":       "ru",
		"block":      block,
		"limit":      limit,
	})
	if code != http.StatusOK {
		t.Fatalf("POST /v1/recommendations = %d, want 200 (body %s)", code, payload)
	}
	var out recResponse
	if err := json.Unmarshal(payload, &out); err != nil {
		t.Fatalf("decode recommendations %q: %v", payload, err)
	}
	if len(out.Items) == 0 {
		t.Fatalf("no recommendation items: %s", payload)
	}
	return out
}

// TestServerEventAffectsRecommendations proves that an event sent through
// /v1/events changes the next /v1/recommendations answer. The baseline call
// runs first, so the change comes from the events, not from the seed.
func TestServerEventAffectsRecommendations(t *testing.T) {
	base := startServer(t)
	const (
		subject     = "it-loop-user"
		readContent = "cnt_demo_4" // ru, topic economy
		// home_top carries the seeded A/B experiment, which can force the
		// control variant and switch personalisation off. A plain block keeps
		// the response personal.
		block = "home_bottom"
		limit = 6
	)

	before := recommend(t, base, subject, block, limit)
	if before.Personalized {
		t.Fatal("personalized = true before any consent or event")
	}
	beforeScores := map[string]float64{}
	for _, it := range before.Items {
		beforeScores[it.ContentID] = it.Score
	}
	beforeScore, ranked := beforeScores[readContent]
	if !ranked {
		t.Fatalf("baseline top-%d %v does not contain %s", limit, keysOf(beforeScores), readContent)
	}

	code, _, payload := do(t, "POST", base+"/v1/privacy/consent", seed.ReaderToken, map[string]any{
		"subject_id": subject, "granted": true, "personalization": true,
	})
	if code != http.StatusOK {
		t.Fatalf("POST /v1/privacy/consent = %d, want 200 (body %s)", code, payload)
	}

	events := make([]map[string]any, 0, 3)
	for i := 1; i <= 3; i++ {
		events = append(events, map[string]any{
			"event_id":   "it-loop-" + strconv.Itoa(i),
			"subject_id": subject,
			"content_id": readContent,
			"type":       "read",
			"lang":       "ru",
			"value":      90,
		})
	}
	code, _, payload = do(t, "POST", base+"/v1/events", seed.ReaderToken, map[string]any{"events": events})
	if code != http.StatusAccepted {
		t.Fatalf("POST /v1/events = %d, want 202 (body %s)", code, payload)
	}
	out := decode(t, payload)
	if accepted, _ := out["accepted"].(float64); int(accepted) != len(events) {
		t.Fatalf("accepted = %v, want %d (body %s)", out["accepted"], len(events), payload)
	}

	after := recommend(t, base, subject, block, limit)
	if !after.Personalized {
		t.Errorf("personalized = false after consent and %d events", len(events))
	}

	topicHint, scored := 0, 0
	afterScore, stillRanked := 0.0, false
	for _, it := range after.Items {
		if it.Source != "personalized" {
			t.Errorf("item %s source = %q, want personalized", it.ContentID, it.Source)
		}
		if strings.Contains(it.Reason, "экономик") {
			topicHint++
		}
		if it.ContentID == readContent {
			stillRanked, afterScore = true, it.Score
		}
		if it.Score > 0 {
			scored++
		}
	}
	if topicHint == 0 {
		t.Errorf("no item explains the read history with the «экономика» topic reason; got %v", reasonsOf(after))
	}
	// The read item was seen, so the generator must push it down: either it
	// leaves the top list or its score drops below the baseline score.
	if stillRanked && afterScore >= beforeScore {
		t.Errorf("score of the read item %s = %v after 3 reads, was %v before; a seen item must score lower", readContent, afterScore, beforeScore)
	}
	if scored == 0 {
		t.Error("all recommendation scores are zero")
	}
}

func keysOf(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func reasonsOf(r recResponse) []string {
	out := make([]string, 0, len(r.Items))
	for _, it := range r.Items {
		out = append(out, it.ContentID+": "+it.Reason)
	}
	return out
}
