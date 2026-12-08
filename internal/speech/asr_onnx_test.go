//go:build onnx

package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"strings"
	"testing"
)

// testdata holds a deterministic CTC stub (ml/asr/make_test_model.py) plus the
// starter vocabulary (ml/asr/export_onnx.py). It is not speech recognition: it
// decodes to "қазақ" for any audio, which is exactly what the WAV -> ONNX ->
// CTC -> text plumbing needs in order to be tested without a trained model.
const (
	testASRModel = "testdata/asr.onnx"
	testASRVocab = "testdata/vocab.txt"
)

// sineWAV builds a mono 16-bit PCM WAV with a 440 Hz tone.
func sineWAV(t *testing.T, rate, millis int) []byte {
	t.Helper()
	frames := rate * millis / 1000
	data := make([]byte, frames*2)
	for i := 0; i < frames; i++ {
		v := int16(16000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		binary.LittleEndian.PutUint16(data[i*2:], uint16(v))
	}
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+len(data)))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(header[22:24], 1) // mono
	binary.LittleEndian.PutUint32(header[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(header[28:32], uint32(rate*2))
	binary.LittleEndian.PutUint16(header[32:34], 2)
	binary.LittleEndian.PutUint16(header[34:36], 16)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(len(data)))
	return append(header, data...)
}

func TestASRTranscribesWAV(t *testing.T) {
	for _, path := range []string{testASRModel, testASRVocab} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing ASR artifact %q (regenerate: python3 ml/asr/export_onnx.py && python3 ml/asr/make_test_model.py): %v", path, err)
		}
	}

	tr, err := newASR(Config{
		ModelPath:     testASRModel,
		VocabPath:     testASRVocab,
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
	})
	if err != nil {
		if strings.Contains(err.Error(), "initialize onnxruntime") {
			t.Skipf("libonnxruntime not available: %v\ninstall it (see docs/ONNX.md) or set OYNEXT_ONNXRUNTIME_LIB", err)
		}
		t.Fatalf("newASR: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

	if got, want := tr.Name(), "onnx-ctc-asr"; got != want {
		t.Fatalf("Name() = %q, want %q", got, want)
	}

	res, err := tr.Transcribe(context.Background(), sineWAV(t, 16000, 400), "")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if res.Text != "қазақ" {
		t.Errorf("Text = %q, want %q (greedy CTC over the stub alignment)", res.Text, "қазақ")
	}
	if res.Lang != "kk" {
		t.Errorf("Lang = %q, want the kk default", res.Lang)
	}
	if res.Model != "onnx-ctc-asr" {
		t.Errorf("Model = %q", res.Model)
	}
	if res.SampleRate != ModelSampleRate {
		t.Errorf("SampleRate = %d, want %d after resampling", res.SampleRate, ModelSampleRate)
	}
	if res.DurationSec <= 0 {
		t.Errorf("DurationSec = %v, want > 0", res.DurationSec)
	}

	// Audio resampled from another rate must still work (22.05 kHz is common).
	res, err = tr.Transcribe(context.Background(), sineWAV(t, 22050, 300), "ru")
	if err != nil {
		t.Fatalf("Transcribe at 22.05 kHz: %v", err)
	}
	if res.Text != "қазақ" || res.Lang != "ru" {
		t.Errorf("got text %q lang %q, want %q lang ru", res.Text, res.Lang, "қазақ")
	}
}

func TestASRRejectsBrokenAudio(t *testing.T) {
	tr, err := newASR(Config{
		ModelPath:     testASRModel,
		VocabPath:     testASRVocab,
		SharedLibPath: os.Getenv("OYNEXT_ONNXRUNTIME_LIB"),
	})
	if err != nil {
		if strings.Contains(err.Error(), "initialize onnxruntime") {
			t.Skipf("libonnxruntime not available: %v", err)
		}
		t.Fatalf("newASR: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

	if _, err := tr.Transcribe(context.Background(), []byte("not a wav"), ""); err == nil {
		t.Error("Transcribe accepted a non-WAV payload")
	}
}

// TestASRWithoutModelKeeps503Path pins the documented behaviour: with no model
// configured the transcriber reports ErrModelUnavailable instead of guessing.
func TestASRWithoutModelKeeps503Path(t *testing.T) {
	tr, err := New(Config{})
	if err != nil {
		t.Fatalf("New without model: %v", err)
	}
	defer func() { _ = tr.Close() }()
	if tr.Name() != "unavailable" {
		t.Fatalf("Name() = %q, want unavailable", tr.Name())
	}
	if _, err := tr.Transcribe(context.Background(), sineWAV(t, 16000, 50), "kk"); !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("err = %v, want ErrModelUnavailable", err)
	}
}
