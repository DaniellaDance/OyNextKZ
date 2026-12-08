package speech

import "strings"

// DecodeCTC performs greedy CTC decoding: argmax per frame, collapse repeated
// tokens and drop the blank class (index 0). The "▁" word-boundary marker used
// by SentencePiece models is rendered as a space.
//
// The vocabulary must contain the blank token at index 0, as exported by
// ml/asr/export_onnx.py.
func DecodeCTC(logits [][]float32, vocab []string) string {
	var b strings.Builder
	prev := -1
	for _, frame := range logits {
		if len(frame) == 0 {
			continue
		}
		best := 0
		for i := 1; i < len(frame); i++ {
			if frame[i] > frame[best] {
				best = i
			}
		}
		if best == prev {
			continue
		}
		prev = best
		if best == 0 || best >= len(vocab) {
			continue
		}
		token := vocab[best]
		if token == "" || token == "<blank>" || token == "<pad>" || token == "<s>" || token == "</s>" {
			continue
		}
		token = strings.ReplaceAll(token, "▁", " ")
		b.WriteString(token)
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}
