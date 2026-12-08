package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewWithoutModelIsUnavailable(t *testing.T) {
	tr, err := New(Config{})
	if err != nil {
		t.Fatalf("New without a model must not fail: %v", err)
	}
	defer tr.Close()
	if tr.Name() != "unavailable" {
		t.Errorf("Name() = %q, want unavailable", tr.Name())
	}
	if _, err := tr.Transcribe(context.Background(), []byte("audio"), "kk"); !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("Transcribe error = %v, want ErrModelUnavailable", err)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("OYNEXT_ASR_MODEL", "/tmp/asr.onnx")
	t.Setenv("OYNEXT_ASR_VOCAB", "/tmp/vocab.txt")
	t.Setenv("OYNEXT_ONNXRUNTIME_LIB", "/tmp/libonnxruntime.so")
	cfg := FromEnv()
	if cfg.ModelPath != "/tmp/asr.onnx" || cfg.VocabPath != "/tmp/vocab.txt" || cfg.SharedLibPath != "/tmp/libonnxruntime.so" {
		t.Errorf("FromEnv = %+v", cfg)
	}
}

func TestLoadVocab(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vocab.txt")
	if err := os.WriteFile(path, []byte("<blank>\r\nа\r\nқазақ\r\n\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vocab, err := LoadVocab(path)
	if err != nil {
		t.Fatalf("LoadVocab: %v", err)
	}
	if len(vocab) != 3 {
		t.Fatalf("vocab = %q, want 3 tokens", vocab)
	}
	if vocab[0] != "<blank>" || vocab[2] != "қазақ" {
		t.Errorf("vocab = %q", vocab)
	}

	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, []byte("\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVocab(empty); err == nil {
		t.Error("LoadVocab accepted an empty vocabulary")
	}
	if _, err := LoadVocab(filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("LoadVocab accepted a missing file")
	}
}

func TestDecodeCTC(t *testing.T) {
	vocab := []string{"<blank>", "a", "▁kazakh", "b"}
	logits := [][]float32{
		{0.1, 0.9, 0.2, 0.3}, // a
		{0.1, 0.9, 0.2, 0.3}, // repeat: collapsed
		{0.9, 0.1, 0.2, 0.3}, // blank: dropped
		{0.1, 0.9, 0.2, 0.3}, // a again
		{0.1, 0.2, 0.9, 0.3}, // word marker
		{0.1, 0.2, 0.1, 0.9}, // b
	}
	if got := DecodeCTC(logits, vocab); got != "aa kazakhb" {
		t.Errorf("DecodeCTC = %q, want %q", got, "aa kazakhb")
	}
	if got := DecodeCTC(nil, vocab); got != "" {
		t.Errorf("DecodeCTC(nil) = %q, want empty", got)
	}
	// An index past the vocabulary must be ignored, not panic.
	if got := DecodeCTC([][]float32{{0, 0, 0, 0, 5}}, vocab); got != "" {
		t.Errorf("DecodeCTC with an out-of-range index = %q, want empty", got)
	}
	if got := DecodeCTC([][]float32{{}}, vocab); got != "" {
		t.Errorf("DecodeCTC with an empty frame = %q, want empty", got)
	}
}

// wav16 builds a mono/stereo 16-bit PCM WAV file from interleaved samples.
func wav16(rate, channels int, pcm []int16) []byte {
	data := make([]byte, len(pcm)*2)
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(v))
	}
	return wavWithBits(rate, channels, 16, data)
}

func wavWithBits(rate, channels, bits int, data []byte) []byte {
	blockAlign := channels * bits / 8
	var b strings.Builder
	b.WriteString("RIFF")
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(36+len(data)))
	b.Write(buf[:])
	b.WriteString("WAVEfmt ")
	binary.LittleEndian.PutUint32(buf[:], 16)
	b.Write(buf[:])
	binary.LittleEndian.PutUint16(buf[:2], 1) // PCM
	b.Write(buf[:2])
	binary.LittleEndian.PutUint16(buf[:2], uint16(channels))
	b.Write(buf[:2])
	binary.LittleEndian.PutUint32(buf[:], uint32(rate))
	b.Write(buf[:])
	binary.LittleEndian.PutUint32(buf[:], uint32(rate*blockAlign))
	b.Write(buf[:])
	binary.LittleEndian.PutUint16(buf[:2], uint16(blockAlign))
	b.Write(buf[:2])
	binary.LittleEndian.PutUint16(buf[:2], uint16(bits))
	b.Write(buf[:2])
	b.WriteString("data")
	binary.LittleEndian.PutUint32(buf[:], uint32(len(data)))
	b.Write(buf[:])
	b.Write(data)
	return []byte(b.String())
}

func TestParseWAVMixesToMono(t *testing.T) {
	pcm := []int16{16384, -16384, 32767, 32767}
	audio, err := ParseWAV(wav16(16000, 2, pcm))
	if err != nil {
		t.Fatalf("ParseWAV: %v", err)
	}
	if audio.SampleRate != 16000 || audio.Channels != 2 {
		t.Fatalf("audio = %+v", audio)
	}
	if len(audio.Samples) != 2 {
		t.Fatalf("samples = %d, want 2 frames", len(audio.Samples))
	}
	if audio.Samples[0] != 0 {
		t.Errorf("first sample = %v, want 0 (average of +0.5 and -0.5)", audio.Samples[0])
	}
	if d := audio.Duration(); d <= 0 {
		t.Errorf("Duration = %v, want > 0", d)
	}
}

func TestParseWAVRejectsBadInput(t *testing.T) {
	cases := map[string][]byte{
		"short":            []byte("RIFF"),
		"not riff":         []byte("JUNKJUNKJUNKJUNK"),
		"unsupported bits": wavWithBits(16000, 1, 12, []byte{1, 2, 3, 4}),
	}
	for name, data := range cases {
		if _, err := ParseWAV(data); err == nil {
			t.Errorf("%s: ParseWAV accepted invalid input", name)
		}
	}
	// A valid header with an empty data chunk is an error, not empty audio.
	empty := wav16(16000, 1, nil)
	if _, err := ParseWAV(empty); err == nil {
		t.Error("ParseWAV accepted an empty data chunk")
	}
}

func TestResample(t *testing.T) {
	in := Audio{SampleRate: 8000, Channels: 1, Samples: make([]float32, 800)}
	out := Resample(in, 16000)
	if out.SampleRate != 16000 {
		t.Errorf("SampleRate = %d, want 16000", out.SampleRate)
	}
	if len(out.Samples) != 1600 {
		t.Errorf("samples = %d, want 1600", len(out.Samples))
	}
	same := Resample(in, 8000)
	if len(same.Samples) != 800 {
		t.Errorf("same-rate resample changed the length to %d", len(same.Samples))
	}
	if got := Resample(Audio{}, 16000); len(got.Samples) != 0 {
		t.Errorf("invalid input produced %d samples", len(got.Samples))
	}
}

func TestAudioDuration(t *testing.T) {
	a := Audio{SampleRate: 8000, Samples: make([]float32, 4000)}
	if d := a.Duration(); d != 500*time.Millisecond {
		t.Errorf("Duration = %v, want 500ms", d)
	}
	if d := (Audio{SampleRate: 0}).Duration(); d != 0 {
		t.Errorf("Duration with no rate = %v, want 0", d)
	}
}
