package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/seed"
)

// These tests build the real oynext binary, start it on a free local port with
// the demo seed and call it over HTTP. They cover the paths an operator and the
// dashboard depend on: /healthz, /readyz, /metrics and /v1/recommendations.

// safeBuf collects process output without racing with the test reader.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startServer builds and runs the server and returns its base URL. The process
// is stopped at the end of the test.
func startServer(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("go toolchain not in PATH: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "oynext")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, out)
	}

	addr := freeAddr(t)
	dataPath := filepath.Join(t.TempDir(), "state.json")
	logs := &safeBuf{}
	cmd := exec.Command(bin, "-addr", addr, "-data", dataPath, "-seed=true")
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(stopped)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-stopped
		}
		if t.Failed() {
			t.Logf("server log:\n%s", logs.String())
		}
	})

	base := "http://" + addr
	waitForHealth(t, base+"/healthz", logs)
	return base
}

// freeAddr reserves a port on the loopback interface and returns its address.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitForHealth(t *testing.T, url string, logs *safeBuf) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := client.Get(url); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("server never answered %s\nlog:\n%s", url, logs.String())
}

func do(t *testing.T, method, url, token string, body any) (int, http.Header, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body of %s %s: %v", method, url, err)
	}
	return res.StatusCode, res.Header, payload
}

func decode(t *testing.T, payload []byte) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(payload, &out); err != nil {
		t.Fatalf("decode %q: %v", payload, err)
	}
	return out
}

// TestServerEndpoints runs the four operational paths against the real binary
// and the demo seed.
func TestServerEndpoints(t *testing.T) {
	base := startServer(t)

	t.Run("healthz", func(t *testing.T) {
		code, _, payload := do(t, "GET", base+"/healthz", "", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want 200 (body %s)", code, payload)
		}
		out := decode(t, payload)
		if out["status"] != "ok" {
			t.Errorf("status = %v, want ok", out["status"])
		}
		if tenants, _ := out["tenants"].(float64); tenants < 1 {
			t.Errorf("tenants = %v, want >= 1 (seed must run)", out["tenants"])
		}
		if contents, _ := out["contents"].(float64); contents < 1 {
			t.Errorf("contents = %v, want >= 1", out["contents"])
		}
	})

	t.Run("readyz", func(t *testing.T) {
		code, _, payload := do(t, "GET", base+"/readyz", "", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /readyz = %d, want 200 (body %s)", code, payload)
		}
		out := decode(t, payload)
		if ready, _ := out["ready"].(bool); !ready {
			t.Errorf("ready = %v, want true", out["ready"])
		}
	})

	t.Run("metrics", func(t *testing.T) {
		code, header, payload := do(t, "GET", base+"/metrics", "", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /metrics = %d, want 200", code)
		}
		if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("Content-Type = %q, want text/plain", ct)
		}
		text := string(payload)
		for _, want := range []string{
			"oynext_http_requests_total",
			"oynext_http_request_seconds_sum",
			`route="GET /healthz"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("/metrics body is missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("recommendations", func(t *testing.T) {
		code, _, payload := do(t, "POST", base+"/v1/recommendations", seed.ReaderToken, map[string]any{
			"subject_id": "it-user-1",
			"lang":       "ru",
			"block":      "home_top",
			"limit":      5,
		})
		if code != http.StatusOK {
			t.Fatalf("POST /v1/recommendations = %d, want 200 (body %s)", code, payload)
		}
		out := decode(t, payload)
		items, _ := out["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("no recommendation items: %s", payload)
		}
		if block, _ := out["block"].(string); block != "home_top" {
			t.Errorf("block = %v, want home_top", out["block"])
		}
		if variant, _ := out["variant"].(string); variant == "" {
			t.Errorf("variant is empty; the seeded experiment must run")
		}
		first, _ := items[0].(map[string]any)
		if id, _ := first["content_id"].(string); id == "" {
			t.Errorf("first item has no content_id: %v", first)
		}
	})

	t.Run("recommendations without a key", func(t *testing.T) {
		code, _, _ := do(t, "POST", base+"/v1/recommendations", "", map[string]any{
			"subject_id": "it-user-2",
			"lang":       "ru",
		})
		if code != http.StatusUnauthorized {
			t.Fatalf("POST /v1/recommendations without a key = %d, want 401", code)
		}
	})
}

// TestServerStartsWithoutSeed keeps the "empty store" path visible: readiness
// must fail when there is no tenant, instead of returning 200.
func TestServerStartsWithoutSeed(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "oynext")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, out)
	}
	addr := freeAddr(t)
	logs := &safeBuf{}
	cmd := exec.Command(bin, "-addr", addr, "-data", "", "-seed=false")
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(stopped)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-stopped
		}
	})

	base := "http://" + addr
	waitForHealth(t, base+"/healthz", logs)
	code, _, payload := do(t, "GET", base+"/readyz", "", nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz without a tenant = %d, want 503 (body %s)", code, payload)
	}
	if ready, _ := decode(t, payload)["ready"].(bool); ready {
		t.Error("ready = true, want false on an empty store")
	}
}
