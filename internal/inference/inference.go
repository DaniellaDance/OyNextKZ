// Package inference defines the model-serving seam of the platform.
//
// The contract is deliberately narrow: offline Python jobs train the ranking
// model and export it to ONNX; the Go service loads that ONNX file and scores
// candidate batches in-process (no network hop, no Python in the hot path).
//
// FeatureVersion and FeatureNames are the shared contract with ml/features.py.
// Changing their order or count is a breaking model change and requires bumping
// FeatureVersion and retraining.
package inference

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// FeatureVersion is embedded in the exported model metadata.
const FeatureVersion = 1

// FeatureNames is the ONNX input vector layout (one float32 row per candidate).
var FeatureNames = []string{
	"bias",
	"freshness",
	"popularity",
	"topic_affinity",
	"type_affinity",
	"content_affinity",
	"lang_match",
	"is_promoted",
	"seen_recent",
	"age_days_norm",
	"views_log",
	"reads_log",
	"completes_log",
	"tenure_events",
}

// Input is one candidate row. Values are pre-normalised to roughly 0..1 so the
// trained model and the Go heuristic see the same scale.
type Input struct {
	Freshness       float64
	Popularity      float64
	TopicAffinity   float64
	TypeAffinity    float64
	ContentAffinity float64
	LangMatch       float64
	IsPromoted      float64
	SeenRecent      float64
	AgeDaysNorm     float64
	ViewsLog        float64
	ReadsLog        float64
	CompletesLog    float64
	TenureEvents    float64
}

// Vector flattens the row in FeatureNames order.
func (in Input) Vector() []float32 {
	return []float32{
		1, // bias
		float32(in.Freshness),
		float32(in.Popularity),
		float32(in.TopicAffinity),
		float32(in.TypeAffinity),
		float32(in.ContentAffinity),
		float32(in.LangMatch),
		float32(in.IsPromoted),
		float32(in.SeenRecent),
		float32(in.AgeDaysNorm),
		float32(in.ViewsLog),
		float32(in.ReadsLog),
		float32(in.CompletesLog),
		float32(in.TenureEvents),
	}
}

// Build assembles a feature row for one candidate.
func Build(prof *model.Profile, c model.Content, lang string, freshness, popularity, relevance float64, promoted, seen bool, now time.Time) Input {
	in := Input{
		Freshness:     freshness,
		Popularity:    popularity,
		TopicAffinity: relevance,
		LangMatch:     boolFloat(c.Lang == lang),
		IsPromoted:    boolFloat(promoted),
		SeenRecent:    boolFloat(seen),
		ViewsLog:      math.Log1p(float64(c.Views)),
		ReadsLog:      math.Log1p(float64(c.Reads)),
		CompletesLog:  math.Log1p(float64(c.Completes)),
	}
	if prof != nil {
		in.TypeAffinity = clamp01(prof.TypeAffinity[c.Type])
		in.ContentAffinity = clamp01(prof.ContentAffinity[c.ID])
		in.TenureEvents = math.Log1p(float64(prof.EventCount))
	}
	if !c.PublishedAt.IsZero() {
		age := now.Sub(c.PublishedAt).Hours() / 24
		if age < 0 {
			age = 0
		}
		in.AgeDaysNorm = math.Min(1, age/30)
	}
	return in
}

// Scorer scores a batch of candidates. Higher is better; values should be in
// [0,1] so they can be blended with the pipeline score.
type Scorer interface {
	Name() string
	Score(ctx context.Context, batch [][]float32) ([]float64, error)
	Close() error
}

// Config describes how to load the ranking model.
type Config struct {
	// ModelPath is the exported ONNX file. Empty means "use the heuristic".
	ModelPath string
	// SharedLibPath overrides the onnxruntime shared library location.
	SharedLibPath string
	// Threads is the intra-op thread count.
	Threads int
	// ModelWeight is the blend weight of the model score (0..1).
	ModelWeight float64
}

// FromEnv reads OYNEXT_ONNX_MODEL, OYNEXT_ONNXRUNTIME_LIB, OYNEXT_ONNX_THREADS
// and OYNEXT_MODEL_WEIGHT.
func FromEnv() Config {
	cfg := Config{
		ModelPath:     os.Getenv("OYNEXT_ONNX_MODEL"),
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
		Threads:       2,
		ModelWeight:   0.4,
	}
	if v, err := strconv.Atoi(os.Getenv("OYNEXT_ONNX_THREADS")); err == nil && v > 0 {
		cfg.Threads = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("OYNEXT_MODEL_WEIGHT"), 64); err == nil && v > 0 && v <= 1 {
		cfg.ModelWeight = v
	}
	return cfg
}

// Load returns the ONNX scorer when a model path is configured, otherwise the
// built-in heuristic. The caller should fall back to Heuristic() on error so a
// missing runtime never takes recommendations down (spec: resilient fallback).
func Load(ctx context.Context, cfg Config) (Scorer, error) {
	if cfg.ModelPath == "" {
		return Heuristic(), nil
	}
	s, err := newONNXScorer(cfg)
	if err != nil {
		return nil, fmt.Errorf("load onnx model %q: %w", cfg.ModelPath, err)
	}
	return s, nil
}

// Heuristic is a transparent linear model used before a trained ONNX model is
// available. It is also the reference implementation of the feature contract.
func Heuristic() Scorer { return heuristic{} }

type heuristic struct{}

// heuristicWeights mirrors the default coefficients in ml/train.py.
var heuristicWeights = []float64{
	-0.90, // bias
	1.40,  // freshness
	1.20,  // popularity
	2.00,  // topic_affinity
	0.40,  // type_affinity
	0.50,  // content_affinity
	0.90,  // lang_match
	0.60,  // is_promoted
	-0.50, // seen_recent
	-0.05, // age_days_norm
	0.15,  // views_log
	0.20,  // reads_log
	0.25,  // completes_log
	0.10,  // tenure_events
}

func (heuristic) Name() string { return "heuristic-linear-v1" }

func (heuristic) Score(_ context.Context, batch [][]float32) ([]float64, error) {
	out := make([]float64, len(batch))
	for i, row := range batch {
		if len(row) != len(heuristicWeights) {
			return nil, fmt.Errorf("feature vector has %d values, want %d", len(row), len(heuristicWeights))
		}
		sum := 0.0
		for j, v := range row {
			sum += float64(v) * heuristicWeights[j]
		}
		out[i] = sigmoid(sum)
	}
	return out, nil
}

func (heuristic) Close() error { return nil }

func sigmoid(x float64) float64 { return 1 / (1 + math.Exp(-x)) }

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
