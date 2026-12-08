"""Build a tiny CTC model that exercises the ASR seam end to end.

The Go side (internal/speech) expects:
  - input  "audio": float32 [1, N] mono PCM at 16 kHz
  - output "logits": float32 [1, T, V] with V = len(vocab)
  - vocab file: one token per line, blank at index 0

This model is NOT speech recognition: it emits a fixed, input-independent
alignment that decodes (greedy CTC) into SPELLED_TEXT. It exists so the WAV ->
ONNX -> CTC -> text path is covered by tests instead of being skipped while a
real Whisper export is still missing.

Usage:
    python3 ml/asr/make_test_model.py  # writes internal/speech/testdata/
"""

import argparse
import os

import numpy as np
import onnx
from onnx import TensorProto, helper, numpy_helper

# What the model "says". Each character is separated by a blank frame so CTC
# does not collapse the repeated vowels in "қазақ".
SPELLED_TEXT = "қазақ"


def build_vocab() -> list[str]:
    """Blank plus the distinct characters of SPELLED_TEXT.

    Kept deliberately tiny: the model's bias tensor is T x V floats, so a
    minimal vocabulary keeps asr.onnx small and easy to review.
    """
    tokens = ["<blank>"]
    for char in SPELLED_TEXT:
        if char not in tokens:
            tokens.append(char)
    return tokens


def build(vocab: list[str]) -> onnx.ModelProto:
    classes = len(vocab)
    frames = len(SPELLED_TEXT) * 2 - 1

    # Bias tensor: a strong peak for the token of the frame, zeros elsewhere.
    # All-zero frames decode to blank because argmax keeps index 0 on ties.
    bias = np.zeros((1, frames, classes), dtype=np.float32)
    for frame, char in enumerate(SPELLED_TEXT):
        if char not in vocab:
            raise SystemExit(f"token {char!r} is missing from the vocabulary")
        bias[0, frame * 2, vocab.index(char)] = 12.0

    # The acoustic input is folded into the graph (mean * 0) so the model keeps
    # the real input signature, but the emitted alignment stays deterministic.
    zero = np.zeros((1,), dtype=np.float32)

    graph = helper.make_graph(
        nodes=[
            helper.make_node("ReduceMean", ["audio"], ["mean"], axes=[1], keepdims=1),
            helper.make_node("Mul", ["mean", "zero"], ["silent"]),
            helper.make_node("Expand", ["silent", "logits_shape"], ["expanded"]),
            helper.make_node("Add", ["expanded", "bias"], ["logits"]),
        ],
        name="oynext-asr-test",
        inputs=[
            helper.make_tensor_value_info("audio", TensorProto.FLOAT, [1, None]),
        ],
        outputs=[
            helper.make_tensor_value_info("logits", TensorProto.FLOAT, [1, frames, classes]),
        ],
        initializer=[
            numpy_helper.from_array(zero, name="zero"),
            numpy_helper.from_array(
                np.asarray([1, frames, classes], dtype=np.int64), name="logits_shape"
            ),
            numpy_helper.from_array(bias, name="bias"),
        ],
    )
    model = helper.make_model(
        graph,
        producer_name="oynext-asr-test-model",
        opset_imports=[helper.make_opsetid("", 15)],
    )
    model.doc_string = (
        "Deterministic CTC stub for the internal/speech contract tests. "
        "Decodes to %r." % SPELLED_TEXT
    )
    onnx.checker.check_model(model)
    return model


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="internal/speech/testdata/asr.onnx")
    ap.add_argument("--vocab-out", default="internal/speech/testdata/vocab.txt")
    args = ap.parse_args()

    vocab = build_vocab()
    model = build(vocab)
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    onnx.save(model, args.out)
    with open(args.vocab_out, "w", encoding="utf-8") as f:
        for token in vocab:
            f.write(token + "\n")
    print(f"model {len(model.SerializeToString())} bytes -> {args.out}")
    print(f"vocab {len(vocab)} tokens -> {args.vocab_out}")
    print(f"decodes to: {SPELLED_TEXT!r}")


if __name__ == "__main__":
    main()
