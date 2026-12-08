"""Build a tiny ONNX ranking model used by the Go contract tests.

The model mirrors internal/inference.heuristicWeights as a logistic regression:

    output = sigmoid(input @ w)

so it has the same signature the Go service expects: one float32 input named
"input" with shape [N, len(FEATURE_NAMES)] and one float32 output named
"output" with shape [N, 1]. It is not trained; it exists so the ONNX code path
and the tensor plumbing can be exercised without shipping a real model.

Usage:
    python3 ml/make_test_model.py \
        --out internal/inference/testdata/scorer.onnx
"""

import argparse
import os

import numpy as np
import onnx
from onnx import TensorProto, helper, numpy_helper

from features import FEATURE_NAMES

# Mirrors inference.heuristicWeights in internal/inference/inference.go.
HEURISTIC_WEIGHTS = [
    -0.90,  # bias
    1.40,   # freshness
    1.20,   # popularity
    2.00,   # topic_affinity
    0.40,   # type_affinity
    0.50,   # content_affinity
    0.90,   # lang_match
    0.60,   # is_promoted
    -0.50,  # seen_recent
    -0.05,  # age_days_norm
    0.15,   # views_log
    0.20,   # reads_log
    0.25,   # completes_log
    0.10,   # tenure_events
]


def build() -> onnx.ModelProto:
    dims = len(FEATURE_NAMES)
    # The first feature is the constant bias term, so it carries the intercept.
    weights = np.zeros((dims, 1), dtype=np.float32)
    weights[1:, 0] = HEURISTIC_WEIGHTS[1:]
    bias = np.asarray([HEURISTIC_WEIGHTS[0]], dtype=np.float32)

    graph = helper.make_graph(
        nodes=[
            helper.make_node("MatMul", ["input", "weights"], ["logits"]),
            helper.make_node("Add", ["logits", "bias"], ["shifted"]),
            helper.make_node("Sigmoid", ["shifted"], ["output"]),
        ],
        name="oynext-ranker",
        inputs=[
            helper.make_tensor_value_info("input", TensorProto.FLOAT, [None, dims]),
        ],
        outputs=[
            helper.make_tensor_value_info("output", TensorProto.FLOAT, [None, 1]),
        ],
        initializer=[
            numpy_helper.from_array(weights, name="weights"),
            numpy_helper.from_array(bias, name="bias"),
        ],
    )
    model = helper.make_model(
        graph,
        producer_name="oynext-test-model",
        opset_imports=[helper.make_opsetid("", 15)],
    )
    model.doc_string = (
        "Tiny logistic-regression ranker with the feature contract of "
        "internal/inference. Feature version 1, %d features." % dims
    )
    onnx.checker.check_model(model)
    return model


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="internal/inference/testdata/scorer.onnx")
    args = ap.parse_args()

    model = build()
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    onnx.save(model, args.out)
    print(f"{len(model.SerializeToString())} bytes written to {args.out}")


if __name__ == "__main__":
    main()
