package inference

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func TestFeatureContract(t *testing.T) {
	if len(FeatureNames) != 14 {
		t.Fatalf("FeatureNames has %d entries, want 14", len(FeatureNames))
	}
	if FeatureVersion != 1 {
		t.Errorf("FeatureVersion = %d, want 1", FeatureVersion)
	}
	v := Input{}.Vector()
	if len(v) != len(FeatureNames) {
		t.Fatalf("Vector() length = %d, want %d", len(v), len(FeatureNames))
	}
	if v[0] != 1 {
		t.Errorf("first feature = %v, want the constant bias 1", v[0])
	}
}

func TestHeuristicRanksAndClamps(t *testing.T) {
	s := Heuristic()
	if s.Name() != "heuristic-linear-v1" {
		t.Fatalf("Name() = %q", s.Name())
	}
	out, err := s.Score(context.Background(), [][]float32{
		Input{Freshness: 1, Popularity: 1, TopicAffinity: 1, LangMatch: 1}.Vector(),
		Input{}.Vector(),
	})
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("Score returned %d values, want 2", len(out))
	}
	for i, v := range out {
		if v < 0 || v > 1 {
			t.Errorf("score[%d] = %v, want in [0,1]", i, v)
		}
	}
	if out[0] <= out[1] {
		t.Errorf("strong candidate scored %v, empty candidate %v", out[0], out[1])
	}
	if _, err := s.Score(context.Background(), [][]float32{{1, 2}}); err == nil {
		t.Error("Score accepted a vector with the wrong length")
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestLoadFallsBackToHeuristic(t *testing.T) {
	s, err := Load(context.Background(), Config{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	defer s.Close()
	if s.Name() != "heuristic-linear-v1" {
		t.Fatalf("Name() = %q, want the heuristic", s.Name())
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("OYNEXT_ONNX_MODEL", "/tmp/ranker.onnx")
	t.Setenv("OYNEXT_ONNXRUNTIME_LIB", "/tmp/libonnxruntime.so")
	t.Setenv("OYNEXT_ONNX_THREADS", "4")
	t.Setenv("OYNEXT_MODEL_WEIGHT", "0.25")
	cfg := FromEnv()
	if cfg.ModelPath != "/tmp/ranker.onnx" || cfg.SharedLibPath != "/tmp/libonnxruntime.so" {
		t.Errorf("paths = %+v", cfg)
	}
	if cfg.Threads != 4 {
		t.Errorf("Threads = %d, want 4", cfg.Threads)
	}
	if cfg.ModelWeight != 0.25 {
		t.Errorf("ModelWeight = %v, want 0.25", cfg.ModelWeight)
	}

	// Invalid values fall back to the defaults.
	t.Setenv("OYNEXT_ONNX_THREADS", "many")
	t.Setenv("OYNEXT_MODEL_WEIGHT", "3")
	cfg = FromEnv()
	if cfg.Threads != 2 {
		t.Errorf("Threads = %d, want the default 2", cfg.Threads)
	}
	if cfg.ModelWeight != 0.4 {
		t.Errorf("ModelWeight = %v, want the default 0.4", cfg.ModelWeight)
	}
}

func TestBuild(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	prof := &model.Profile{
		TypeAffinity:    map[string]float64{model.ContentVideo: 0.6, model.ContentArticle: 1.5},
		ContentAffinity: map[string]float64{"c1": 0.4},
		EventCount:      9,
	}
	c := model.Content{ID: "c1", Lang: "kk", Type: model.ContentVideo, Views: 99, Reads: 9, Completes: 1, PublishedAt: now.AddDate(0, 0, -15)}
	in := Build(prof, c, "ru", 0.8, 0.5, 0.3, true, true, now)

	if math.Abs(in.Freshness-0.8) > 1e-9 || math.Abs(in.Popularity-0.5) > 1e-9 || math.Abs(in.TopicAffinity-0.3) > 1e-9 {
		t.Errorf("input = %+v", in)
	}
	if in.LangMatch != 0 {
		t.Errorf("LangMatch = %v, want 0 for a kk item served to ru", in.LangMatch)
	}
	if in.IsPromoted != 1 || in.SeenRecent != 1 {
		t.Errorf("promoted/seen = %v/%v, want 1/1", in.IsPromoted, in.SeenRecent)
	}
	if math.Abs(in.AgeDaysNorm-0.5) > 1e-9 {
		t.Errorf("AgeDaysNorm = %v, want 0.5", in.AgeDaysNorm)
	}
	if in.TypeAffinity != 0.6 {
		t.Errorf("TypeAffinity = %v, want 0.6", in.TypeAffinity)
	}
	if in.ContentAffinity != 0.4 {
		t.Errorf("ContentAffinity = %v", in.ContentAffinity)
	}
	if math.Abs(in.TenureEvents-math.Log1p(9)) > 1e-9 {
		t.Errorf("TenureEvents = %v", in.TenureEvents)
	}
	// A clamped affinity out of range must not reach the model.
	if got := Build(&model.Profile{TypeAffinity: map[string]float64{model.ContentArticle: 3}}, model.Content{Type: model.ContentArticle}, "ru", 0, 0, 0, false, false, now).TypeAffinity; got != 1 {
		t.Errorf("clamped affinity = %v, want 1", got)
	}
	// A future publication date must not produce a negative age.
	future := Build(nil, model.Content{PublishedAt: now.AddDate(0, 0, 5)}, "ru", 0, 0, 0, false, false, now)
	if future.AgeDaysNorm != 0 {
		t.Errorf("AgeDaysNorm = %v for a future item, want 0", future.AgeDaysNorm)
	}
}
