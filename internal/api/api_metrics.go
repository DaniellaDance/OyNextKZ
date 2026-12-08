// Package api exposes the HTTP surface: event collection, recommendations,
// content ingestion and review, editorial rules, analytics, experiments and
// privacy controls.
package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type metrics struct {
	mu       sync.Mutex
	requests map[string]int64
	duration map[string]float64
	events   int64
}

func newMetrics() *metrics {
	return &metrics{requests: map[string]int64{}, duration: map[string]float64{}}
}

func (m *metrics) addEvents(n int64) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	m.events += n
	m.mu.Unlock()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (m *metrics) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		key := r.Method + " " + normalizePath(r.URL.Path)
		m.mu.Lock()
		m.requests[key]++
		m.duration[key] += time.Since(start).Seconds()
		m.mu.Unlock()
	})
}

func normalizePath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if len(p) > 16 && strings.ContainsAny(p, "0123456789abcdef") {
			parts[i] = ":id"
		}
	}
	if len(parts) == 0 || parts[0] == "" {
		return "/"
	}
	return "/" + strings.Join(parts, "/")
}

func (m *metrics) render() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	b.WriteString("# HELP oynext_http_requests_total HTTP requests by route.\n")
	b.WriteString("# TYPE oynext_http_requests_total counter\n")
	keys := make([]string, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "oynext_http_requests_total{route=%q} %d\n", k, m.requests[k])
	}
	b.WriteString("# HELP oynext_http_request_seconds_sum Total request time by route.\n")
	b.WriteString("# TYPE oynext_http_request_seconds_sum counter\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "oynext_http_request_seconds_sum{route=%q} %.6f\n", k, m.duration[k])
	}
	b.WriteString("# HELP oynext_events_accepted_total Accepted behavioural events.\n")
	b.WriteString("# TYPE oynext_events_accepted_total counter\n")
	fmt.Fprintf(&b, "oynext_events_accepted_total %d\n", m.events)
	return b.String()
}
