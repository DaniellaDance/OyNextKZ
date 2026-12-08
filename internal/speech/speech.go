// Package speech turns a spoken request into text so the platform can answer
// with relevant content. The acoustic model is trained offline (Python) and
// exported to ONNX; Go runs it in-process behind the `onnx` build tag.
//
// The default build ships without an acoustic model: Transcribe returns
// ErrModelUnavailable and the API answers 503 with a clear code instead of
// pretending to understand audio.
package speech

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// ErrModelUnavailable is returned when no acoustic model is configured.
var ErrModelUnavailable = errors.New("asr model is not configured")

// Result is a decoded utterance.
type Result struct {
	Text        string        `json:"text"`
	Lang        string        `json:"lang"`
	Model       string        `json:"model"`
	Duration    time.Duration `json:"-"`
	DurationSec float64       `json:"duration_sec"`
	SampleRate  int           `json:"sample_rate"`
}

// Transcriber converts audio bytes (WAV, 16 kHz mono preferred) to text.
type Transcriber interface {
	Name() string
	Transcribe(ctx context.Context, audio []byte, langHint string) (Result, error)
	Close() error
}

// Config points at the exported ASR artifacts.
type Config struct {
	// ModelPath is the ONNX CTC model (input "audio" float32 [1,N] PCM at 16 kHz,
	// output "logits" float32 [1,T,V]).
	ModelPath string
	// VocabPath is a newline-separated token table; line 1 is the CTC blank.
	VocabPath string
	// SharedLibPath overrides the onnxruntime shared library.
	SharedLibPath string
}

// FromEnv reads OYNEXT_ASR_MODEL, OYNEXT_ASR_VOCAB and OYNEXT_ONNXRUNTIME_LIB.
func FromEnv() Config {
	return Config{
		ModelPath:     os.Getenv("OYNEXT_ASR_MODEL"),
		VocabPath:     os.Getenv("OYNEXT_ASR_VOCAB"),
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
	}
}

// New returns the ONNX transcriber when a model is configured, otherwise an
// unavailable transcriber (not an error, so the rest of the service starts).
func New(cfg Config) (Transcriber, error) {
	if strings.TrimSpace(cfg.ModelPath) == "" {
		return unavailable{}, nil
	}
	return newASR(cfg)
}

type unavailable struct{}

func (unavailable) Name() string { return "unavailable" }

func (unavailable) Transcribe(context.Context, []byte, string) (Result, error) {
	return Result{}, ErrModelUnavailable
}

func (unavailable) Close() error { return nil }

// LoadVocab reads a newline-separated token table.
func LoadVocab(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read vocab: %w", err)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 2 {
		return nil, fmt.Errorf("vocab %q is empty", path)
	}
	return lines, nil
}
