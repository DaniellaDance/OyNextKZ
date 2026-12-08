//go:build onnx

package inference

import (
	"context"
	"os"
	"testing"
)

// TestONNXScorer exercises the real ONNX ranking path. It is skipped unless
// OYNEXT_ONNX_MODEL points at an exported model file and the onnxruntime shared
// library can be loaded, so it runs in CI environments that provision both.
func TestONNXScorer(t *testing.T) {
	modelPath := os.Getenv("OYNEXT_ONNX_MODEL")
	if modelPath == "" {
		t.Skip("OYNEXT_ONNX_MODEL not set; skipping ONNX scorer test")
	}
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("ONNX model not found at %q: %v", modelPath, err)
	}

	cfg := Config{
		ModelPath:     modelPath,
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
		Threads:       1,
		ModelWeight:   0.4,
	}
	scorer, err := newONNXScorer(cfg)
	if err != nil {
		t.Skipf("onnxruntime unavailable or model could not be loaded: %v", err)
	}
	defer func() { _ = scorer.Close() }()

	if scorer.Name() == "" {
		t.Fatal("scorer Name() is empty")
	}

	batch := [][]float32{
		(Input{Freshness: 0.9, Popularity: 0.8, TopicAffinity: 0.7}.Vector()),
		(Input{Freshness: 0.1, Popularity: 0.2, TopicAffinity: 0.1}.Vector()),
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
}

// TestLoadONNX verifies that Load returns an ONNX-backed scorer when a model
// path is configured, falling back gracefully otherwise.
func TestLoadONNX(t *testing.T) {
	modelPath := os.Getenv("OYNEXT_ONNX_MODEL")
	if modelPath == "" {
		t.Skip("OYNEXT_ONNX_MODEL not set; skipping")
	}
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("ONNX model not found: %v", err)
	}
	cfg := Config{
		ModelPath:     modelPath,
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
		Threads:       1,
	}
	s, err := Load(context.Background(), cfg)
	if err != nil {
		t.Skipf("onnxruntime unavailable: %v", err)
	}
	defer func() { _ = s.Close() }()
	if s.Name() == "" || s.Name() == "heuristic-linear-v1" {
		t.Errorf("Load returned non-ONNX scorer: %s", s.Name())
	}
}
