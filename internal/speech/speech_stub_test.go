//go:build !onnx

package speech

import (
	"strings"
	"testing"
)

// TestNewWithModelNeedsONNXTag pins the default-build contract: a configured
// model is an error until the binary is rebuilt with -tags onnx, so a missing
// runtime never looks like a working transcriber.
func TestNewWithModelNeedsONNXTag(t *testing.T) {
	tr, err := New(Config{ModelPath: "testdata/asr.onnx", VocabPath: "testdata/vocab.txt"})
	if err == nil {
		tr.Close()
		t.Fatal("New with a model succeeded in a build without the onnx tag")
	}
	if !strings.Contains(err.Error(), "onnx") {
		t.Errorf("error = %v, want a hint about the onnx build tag", err)
	}
}
