//go:build onnx

package inference

import (
	"context"
	"os"
	"strings"
	"testing"
)

// defaultModelPath points at the tiny model committed under testdata. It has the
// same signature as a trained ranker (input [N,14] -> output [N,1]) and is
// regenerated with ml/make_test_model.py, so the ONNX path is exercised on every
// run instead of being skipped.
const defaultModelPath = "testdata/scorer.onnx"

// testModelPath returns OYNEXT_ONNX_MODEL when set (a trained model), otherwise
// the committed test model.
func testModelPath(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("OYNEXT_ONNX_MODEL"); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("OYNEXT_ONNX_MODEL points at %q: %v", p, err)
		}
		return p
	}
	if _, err := os.Stat(defaultModelPath); err != nil {
		t.Fatalf("test model missing at %q (regenerate: python3 ml/make_test_model.py): %v", defaultModelPath, err)
	}
	return defaultModelPath
}

// newTestScorer builds the real ONNX scorer. A missing libonnxruntime is the one
// condition still skipped, because it is a property of the machine rather than
// of the code; any other failure is fatal.
func newTestScorer(t *testing.T, cfg Config) Scorer {
	t.Helper()
	s, err := newONNXScorer(cfg)
	if err != nil {
		if strings.Contains(err.Error(), "initialize onnxruntime") {
			t.Skipf("libonnxruntime not available: %v\ninstall it (see README, section ONNX) or set OYNEXT_ONNXRUNTIME_LIB", err)
		}
		t.Fatalf("newONNXScorer: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestONNXScorer runs the real ONNX ranking path end to end: it loads the model,
// scores a batch and checks the scores are usable and ordered sensibly.
func TestONNXScorer(t *testing.T) {
	scorer := newTestScorer(t, Config{
		ModelPath:     testModelPath(t),
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
		Threads:       1,
		ModelWeight:   0.4,
	})

	if scorer.Name() == "" {
		t.Fatal("scorer Name() is empty")
	}

	batch := [][]float32{
		Input{Freshness: 0.9, Popularity: 0.8, TopicAffinity: 0.7}.Vector(),
		Input{Freshness: 0.1, Popularity: 0.2, TopicAffinity: 0.1}.Vector(),
	}
	out, err := scorer.Score(context.Background(), batch)
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if len(out) != len(batch) {
		t.Fatalf("Score returned %d values, want %d", len(out), len(batch))
	}
	for i, v := range out {
		if v < 0 || v > 1 {
			t.Errorf("score[%d] = %v, want in [0,1]", i, v)
		}
	}
	t.Logf("model %s scored %v (want both in [0,1])", testModelPath(t), out)
	if out[0] <= out[1] {
		t.Errorf("fresh/popular candidate scored %v, stale candidate %v; expected the first to rank higher", out[0], out[1])
	}

	// A wrong-sized vector must be rejected rather than silently truncated.
	if _, err := scorer.Score(context.Background(), [][]float32{{1, 2, 3}}); err == nil {
		t.Error("Score accepted a vector with the wrong number of features")
	}
}

// TestLoadONNX verifies Load returns an ONNX-backed scorer (not the heuristic)
// when a model path is configured.
func TestLoadONNX(t *testing.T) {
	path := testModelPath(t)
	cfg := Config{
		ModelPath:     path,
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
		Threads:       1,
	}
	s, err := Load(context.Background(), cfg)
	if err != nil {
		if strings.Contains(err.Error(), "initialize onnxruntime") {
			t.Skipf("libonnxruntime not available: %v\ninstall it (see README, section ONNX) or set OYNEXT_ONNXRUNTIME_LIB", err)
		}
		t.Fatalf("Load: %v", err)
	}
	defer func() { _ = s.Close() }()
	if s.Name() == "" || s.Name() == "heuristic-linear-v1" {
		t.Errorf("Load returned non-ONNX scorer: %s", s.Name())
	}
	if _, err := s.Score(context.Background(), [][]float32{Input{Freshness: 1}.Vector()}); err != nil {
		t.Errorf("Score through Load: %v", err)
	}
}

// TestHeuristicWhenNoModel keeps the fallback contract honest: without a model
// path the built-in heuristic is used and never touches ONNX Runtime.
func TestHeuristicWhenNoModel(t *testing.T) {
	s, err := Load(context.Background(), Config{})
	if err != nil {
		t.Fatalf("Load without model: %v", err)
	}
	defer func() { _ = s.Close() }()
	if s.Name() != "heuristic-linear-v1" {
		t.Fatalf("Name() = %q, want heuristic-linear-v1", s.Name())
	}
}
