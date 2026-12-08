//go:build !onnx

package inference

import "errors"

// newONNXScorer is the stub used by default builds. The ONNX runtime binding
// needs CGO and the libonnxruntime shared library, so it is opt-in:
//
//	CGO_ENABLED=1 go build -tags onnx ./cmd/oynext
func newONNXScorer(cfg Config) (Scorer, error) {
	return nil, errors.New("binary built without the onnx tag; rebuild with CGO_ENABLED=1 and -tags onnx")
}
