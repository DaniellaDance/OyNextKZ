// Command loadgen drives the event ingestion endpoint with concurrent clients to
// validate the throughput/latency budget (≥5 000 events/s and p95 ≤ 200 ms are
// the target figures from the specification).
//
// It always asks the API for consent first, because events without consent are
// rejected by design.
//
// Example:
//
//	go run ./cmd/loadgen -url http://localhost:8080 -key demo-ingest-key \
//	    -subjects 5000 -rate 5000 -duration 30s
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type event struct {
	EventID   string  `json:"event_id"`
	SubjectID string  `json:"subject_id"`
	ContentID string  `json:"content_id"`
	Type      string  `json:"type"`
	Lang      string  `json:"lang"`
	Value     float64 `json:"value"`
}

func main() {
	baseURL := flag.String("url", "http://localhost:8080", "API base URL")
	key := flag.String("key", "demo-ingest-key", "API key with the ingest role")
	subjects := flag.Int("subjects", 5000, "number of synthetic subjects")
	rate := flag.Int("rate", 5000, "target events per second")
	duration := flag.Duration("duration", 15*time.Second, "test duration")
	workers := flag.Int("workers", 64, "concurrent HTTP workers")
	flag.Parse()

	client := &http.Client{Timeout: 10 * time.Second}
	if err := ensureConsent(client, *baseURL, *key, *subjects); err != nil {
		fmt.Fprintf(os.Stderr, "consent setup failed: %v\n", err)
		os.Exit(1)
	}

	ids := fetchContentIDs(client, *baseURL, *key)
	if len(ids) == 0 {
		fmt.Fprintln(os.Stderr, "no active content found; start the server with -seed=true")
		os.Exit(1)
	}

	jobs := make(chan event, *rate)
	var accepted, rejected, failed int64
	latencies := make([][]time.Duration, *workers)

	var wg sync.WaitGroup
	startAll := time.Now()
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			local := make([]time.Duration, 0, 1024)
			for ev := range jobs {
				body, _ := json.Marshal(map[string]any{"events": []event{ev}})
				req, err := http.NewRequest(http.MethodPost, *baseURL+"/v1/events", bytes.NewReader(body))
				if err != nil {
					atomic.AddInt64(&failed, 1)
					continue
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+*key)
				t0 := time.Now()
				res, err := client.Do(req)
				took := time.Since(t0)
				if err != nil {
					atomic.AddInt64(&failed, 1)
					continue
				}
				local = append(local, took)
				var parsed struct {
					Accepted int `json:"accepted"`
					Rejected int `json:"rejected"`
				}
				_ = json.NewDecoder(res.Body).Decode(&parsed)
				_, _ = io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if res.StatusCode >= 300 {
					atomic.AddInt64(&failed, 1)
					continue
				}
				atomic.AddInt64(&accepted, int64(parsed.Accepted))
				atomic.AddInt64(&rejected, int64(parsed.Rejected))
			}
			latencies[worker] = local
		}(w)
	}

	interval := time.Duration(float64(time.Second) / float64(*rate))
	if interval <= 0 {
		interval = time.Microsecond
	}
	deadline := time.Now().Add(*duration)
	sent := 0
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		<-ticker.C
		lang := []string{"kk", "ru", "en"}[sent%3]
		ev := event{
			EventID:   newID(),
			SubjectID: fmt.Sprintf("loadgen-%d", sent%*subjects),
			ContentID: ids[sent%len(ids)],
			Type:      []string{"view", "read", "complete", "click"}[sent%4],
			Lang:      lang,
			Value:     float64(10 + sent%120),
		}
		select {
		case jobs <- ev:
			sent++
		default:
			// Queue is full: the target rate is above what the client can push.
		}
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(startAll)

	var all []time.Duration
	for _, l := range latencies {
		all = append(all, l...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	p := func(q float64) time.Duration {
		if len(all) == 0 {
			return 0
		}
		idx := int(math.Ceil(q*float64(len(all)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(all) {
			idx = len(all) - 1
		}
		return all[idx]
	}
	fmt.Printf("sent=%d accepted=%d rejected=%d failed=%d\n", sent, accepted, rejected, failed)
	fmt.Printf("elapsed=%s throughput=%.0f events/s\n", elapsed.Round(time.Millisecond), float64(accepted)/elapsed.Seconds())
	fmt.Printf("latency p50=%s p95=%s p99=%s\n", p(0.50).Round(time.Millisecond), p(0.95).Round(time.Millisecond), p(0.99).Round(time.Millisecond))
	if p(0.95) > 200*time.Millisecond {
		fmt.Println("WARNING: p95 above the 200 ms target")
	}
}

func ensureConsent(client *http.Client, baseURL, key string, subjects int) error {
	// Consent is idempotent; one call per subject keeps the profile realistic.
	batch := 200
	for start := 0; start < subjects; start += batch {
		end := start + batch
		if end > subjects {
			end = subjects
		}
		for i := start; i < end; i++ {
			payload, _ := json.Marshal(map[string]any{
				"subject_id":      fmt.Sprintf("loadgen-%d", i),
				"granted":         true,
				"personalization": true,
			})
			req, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/privacy/consent", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+key)
			res, err := client.Do(req)
			if err != nil {
				return err
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode >= 300 {
				return fmt.Errorf("consent for loadgen-%d: HTTP %d", i, res.StatusCode)
			}
		}
	}
	return nil
}

func fetchContentIDs(client *http.Client, baseURL, key string) []string {
	req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/content?status=active", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return nil
	}
	var parsed struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil
	}
	ids := make([]string, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		if it.ID != "" {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("ev-%d", time.Now().UnixNano())
	}
	return "ev-" + strings.TrimSpace(hex.EncodeToString(b))
}
