//go:build onnx

package speech

import (
	"context"
	"fmt"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// onnxASR runs a CTC acoustic model exported by ml/asr/export_onnx.py.
//
// Contract:
//   - input  "audio": float32 [1, N] mono PCM at 16 kHz
//   - output "logits": float32 [1, T, V] (V = len(vocab))
//
// The model file must be produced with the feature front-end (mel filterbank)
// baked into the graph, so Go only resamples the incoming audio.
type onnxASR struct {
	mu      sync.Mutex
	session *ort.DynamicAdvancedSession
	vocab   []string
}

// ModelSampleRate is the rate the acoustic model expects.
const ModelSampleRate = 16000

func newASR(cfg Config) (Transcriber, error) {
	if cfg.SharedLibPath != "" {
		ort.SetSharedLibraryPath(cfg.SharedLibPath)
	}
	if err := ort.InitializeEnvironment(); err != nil {
		return nil, fmt.Errorf("initialize onnxruntime: %w", err)
	}
	vocab, err := LoadVocab(cfg.VocabPath)
	if err != nil {
		return nil, err
	}
	session, err := ort.NewDynamicAdvancedSession(
		cfg.ModelPath,
		[]string{"audio"},
		[]string{"logits"},
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create asr session: %w", err)
	}
	return &onnxASR{session: session, vocab: vocab}, nil
}

func (s *onnxASR) Name() string { return "onnx-ctc-asr" }

func (s *onnxASR) Transcribe(_ context.Context, raw []byte, langHint string) (Result, error) {
	audio, err := ParseWAV(raw)
	if err != nil {
		return Result{}, fmt.Errorf("decode audio: %w", err)
	}
	audio = Resample(audio, ModelSampleRate)
	if len(audio.Samples) == 0 {
		return Result{}, fmt.Errorf("empty audio")
	}
	if len(audio.Samples) > ModelSampleRate*60 {
		return Result{}, fmt.Errorf("audio is longer than 60 seconds")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	input, err := ort.NewTensor(ort.NewShape(1, int64(len(audio.Samples))), audio.Samples)
	if err != nil {
		return Result{}, fmt.Errorf("input tensor: %w", err)
	}
	defer func() { _ = input.Destroy() }()

	outputs := make([]ort.Value, 1)
	if err := s.session.Run([]ort.Value{input}, outputs); err != nil {
		return Result{}, fmt.Errorf("run asr: %w", err)
	}
	defer func() {
		for _, o := range outputs {
			_ = o.Destroy()
		}
	}()
	if len(outputs) == 0 {
		return Result{}, fmt.Errorf("asr returned no outputs")
	}
	tensor, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return Result{}, fmt.Errorf("unexpected asr output type")
	}
	shape := tensor.GetShape()
	if len(shape) != 3 {
		return Result{}, fmt.Errorf("unexpected asr output shape %v", shape)
	}
	frames, classes := int(shape[1]), int(shape[2])
	data := tensor.GetData()
	logits := make([][]float32, frames)
	for t := 0; t < frames; t++ {
		row := make([]float32, classes)
		copy(row, data[t*classes:(t+1)*classes])
		logits[t] = row
	}
	text := DecodeCTC(logits, s.vocab)
	lang := langHint
	if lang == "" {
		lang = "kk"
	}
	return Result{
		Text:        text,
		Lang:        lang,
		Model:       s.Name(),
		DurationSec: audio.Duration().Seconds(),
		SampleRate:  audio.SampleRate,
	}, nil
}

func (s *onnxASR) Close() error {
	if s.session != nil {
		if err := s.session.Destroy(); err != nil {
			return err
		}
	}
	return ort.DestroyEnvironment()
}
