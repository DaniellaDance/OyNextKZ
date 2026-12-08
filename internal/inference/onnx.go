//go:build onnx

package inference

import (
	"context"
	"fmt"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// onnxScorer runs the exported ranking model through ONNX Runtime.
//
// Build prerequisites:
//   - CGO_ENABLED=1
//   - libonnxruntime shared library available (OYNEXT_ONNXRUNTIME_LIB or the
//     system loader path)
//   - go build -tags onnx ./cmd/oynext
//
// The model is expected to have one float32 input named "input" with shape
// [batch, len(FeatureNames)] and one float32 output named "output" with shape
// [batch, 1]. ml/export_onnx.py produces exactly that signature.
type onnxScorer struct {
	mu      sync.Mutex
	session *ort.AdvancedSession
	input   *ort.Tensor[float32]
	output  *ort.Tensor[float32]
	dims    int
	threads int
}

func newONNXScorer(cfg Config) (Scorer, error) {
	if cfg.SharedLibPath != "" {
		ort.SetSharedLibraryPath(cfg.SharedLibPath)
	}
	if err := ort.InitializeEnvironment(); err != nil {
		return nil, fmt.Errorf("initialize onnxruntime: %w", err)
	}
	dims := len(FeatureNames)
	input, err := ort.NewEmptyTensor[float32](ort.NewShape(1, int64(dims)))
	if err != nil {
		return nil, fmt.Errorf("allocate input tensor: %w", err)
	}
	output, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 1))
	if err != nil {
		return nil, fmt.Errorf("allocate output tensor: %w", err)
	}
	session, err := ort.NewAdvancedSession(
		cfg.ModelPath,
		[]string{"input"},
		[]string{"output"},
		[]ort.Value{input},
		[]ort.Value{output},
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return &onnxScorer{session: session, input: input, output: output, dims: dims, threads: cfg.Threads}, nil
}

func (s *onnxScorer) Name() string { return "onnx:" + "ranking" }

func (s *onnxScorer) Score(_ context.Context, batch [][]float32) ([]float64, error) {
	out := make([]float64, len(batch))
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, row := range batch {
		if len(row) != s.dims {
			return nil, fmt.Errorf("feature vector has %d values, want %d", len(row), s.dims)
		}
		data := s.input.GetData()
		copy(data, row)
		if err := s.session.Run(); err != nil {
			return nil, fmt.Errorf("run model: %w", err)
		}
		o := s.output.GetData()
		if len(o) == 0 {
			return nil, fmt.Errorf("model returned an empty output")
		}
		out[i] = float64(o[0])
	}
	return out, nil
}

func (s *onnxScorer) Close() error {
	if s.session != nil {
		if err := s.session.Destroy(); err != nil {
			return err
		}
	}
	if s.input != nil {
		_ = s.input.Destroy()
	}
	if s.output != nil {
		_ = s.output.Destroy()
	}
	return ort.DestroyEnvironment()
}
