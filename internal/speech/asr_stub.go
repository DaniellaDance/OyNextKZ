//go:build !onnx

package speech

import "errors"

// newASR is the stub used by default builds: the acoustic model needs the ONNX
// Runtime shared library and CGO. Build with -tags onnx to enable it.
func newASR(cfg Config) (Transcriber, error) {
	return nil, errors.New("binary built without the onnx tag; rebuild with CGO_ENABLED=1 and -tags onnx")
}
