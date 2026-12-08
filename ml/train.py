"""Train the ranking model and export it to ONNX.

Inputs:
  --data  path to the NDJSON produced by GET /v1/analytics/export (optional).
          When omitted, a synthetic trilingual dataset is generated so the
          pipeline can be exercised end to end.

Outputs:
  --out   path to the ONNX model (default ml/models/ranker.onnx)
  --meta  path to a JSON sidecar with feature order and metrics

The exported model has one float32 input "input" of shape [N, 14] and one
float32 output "output" of shape [N, 1], matching internal/inference.
"""

import argparse
import json
import math
import os
import random
from datetime import datetime, timedelta, timezone

import numpy as np
import onnx
from onnx import TensorProto, helper, numpy_helper
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import roc_auc_score
from sklearn.model_selection import train_test_split
from skl2onnx import convert_sklearn
from skl2onnx.common.data_types import FloatTensorType

from features import FEATURE_NAMES, build_features

random.seed(42)
np.random.seed(42)


# Target signal of the synthetic dataset, in FEATURE_NAMES order. It follows
# the same signs as the Go heuristic, so a correctly trained model must rank a
# fresh, popular, on-topic candidate above a stale one.
LABEL_WEIGHTS = [
    -1.20,  # bias
    1.60,   # freshness
    1.40,   # popularity
    2.00,   # topic_affinity
    0.50,   # type_affinity
    0.60,   # content_affinity
    0.80,   # lang_match
    0.70,   # is_promoted
    -0.60,  # seen_recent
    -0.20,  # age_days_norm
    0.20,   # views_log
    0.30,   # reads_log
    0.30,   # completes_log
    0.20,   # tenure_events
]


def synthetic_rows(n: int = 4000) -> list[dict]:
    """Generate a labelled trilingual dataset that is learnable end to end.

    Each row is scored with the feature vector the Go service uses and the
    fixed LABEL_WEIGHTS above; the label is a Bernoulli draw of that score.
    """
    topics = ["sport", "politics", "economy", "culture", "technology", "health", "education", "society", "environment"]
    langs = ["kk", "ru", "en"]
    now = datetime.now(timezone.utc)
    rows = []
    for i in range(n):
        lang = random.choice(langs)
        profile = {
            "topic_affinity": 0.8 if random.random() < 0.35 else 0.1,
            "type_affinity": random.random(),
            "content_affinity": random.random(),
            "event_count": random.randint(0, 40),
        }
        row = {
            "content_id": f"syn-{i}",
            "type": random.choice(["article", "video", "audio"]),
            "lang": lang,
            "topics": [random.choice(topics)],
            "views": random.randint(0, 500),
            "reads": random.randint(0, 120),
            "completes": random.randint(0, 40),
            "clicks": random.randint(0, 60),
            # Age is exponential with a one-week mean, so freshness varies.
            "published_at": (now - timedelta(hours=random.expovariate(1 / 168.0))).isoformat(),
            "promoted": random.random() < 0.08,
            "profile": profile,
        }
        feats = build_features(row, lang, promoted=row["promoted"], profile=profile, now=now)
        rows.append((row, sum(w * f for w, f in zip(LABEL_WEIGHTS, feats))))

    # Centre the target so the label is not almost always 1 (most rows are
    # popular enough that the raw score saturates the sigmoid).
    offset = sum(z for _, z in rows) / len(rows)
    out = []
    for row, z in rows:
        p = 1 / (1 + math.exp(-(z - offset) + random.gauss(0, 0.5)))
        row["label"] = 1 if random.random() < p else 0
        out.append(row)
    return out


def load_ndjson(path: str) -> list[dict]:
    rows = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    # The export endpoint has no labels; derive a weak label from engagement.
    for r in rows:
        r.setdefault("label", 1 if r.get("reads", 0) > 0 or r.get("completes", 0) > 0 else 0)
        r.setdefault("profile", {"topic_affinity": 0.3, "type_affinity": 0.2, "content_affinity": 0.1, "event_count": 5})
        r.setdefault("promoted", False)
        r.setdefault("published_at", None)
    return rows


def build_matrix(rows: list[dict], lang_filter: str | None = None):
    X, y = [], []
    for r in rows:
        lang = r.get("lang", "ru")
        if lang_filter and lang != lang_filter:
            continue
        feats = build_features(r, lang, promoted=r.get("promoted", False), seen=False, profile=r.get("profile"))
        X.append(feats)
        y.append(int(r.get("label", 0)))
    return np.asarray(X, dtype=np.float32), np.asarray(y, dtype=np.int64)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", default=None, help="NDJSON from /v1/analytics/export")
    ap.add_argument("--out", default="ml/models/ranker.onnx")
    ap.add_argument("--meta", default="ml/models/ranker.meta.json")
    ap.add_argument("--lang", default=None, help="train for a single language")
    args = ap.parse_args()

    rows = load_ndjson(args.data) if args.data else synthetic_rows()
    X, y = build_matrix(rows, args.lang)
    if len(set(y.tolist())) < 2:
        # Force a second class so the model is trainable on tiny inputs.
        y[0] = 1 - int(y[0])

    Xtr, Xte, ytr, yte = train_test_split(X, y, test_size=0.2, random_state=42, stratify=y if len(set(y.tolist())) > 1 else None)
    model = LogisticRegression(max_iter=2000, class_weight="balanced")
    model.fit(Xtr, ytr)

    try:
        proba = model.predict_proba(Xte)[:, 1]
        auc = float(roc_auc_score(yte, proba))
    except Exception:
        auc = 0.0

    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    initial_type = [("input", FloatTensorType([None, len(FEATURE_NAMES)]))]
    onnx_model = convert_sklearn(model, initial_types=initial_type, target_opset=15,
                                options={"zipmap": False})
    # skl2onnx emits two outputs: "label" and "probabilities" of shape [N, 2].
    # The Go service expects one score in [0,1] named "output" with shape [N, 1],
    # so keep only the positive-class column and drop the label output.
    graph = onnx_model.graph
    graph.initializer.extend([
        numpy_helper.from_array(np.array([1], dtype=np.int64), name="class_start"),
        numpy_helper.from_array(np.array([2], dtype=np.int64), name="class_end"),
        numpy_helper.from_array(np.array([1], dtype=np.int64), name="class_axis"),
    ])
    graph.node.append(helper.make_node(
        "Slice",
        ["probabilities", "class_start", "class_end", "class_axis"],
        ["output"],
        name="positive_class",
    ))
    del graph.output[:]
    graph.output.append(helper.make_tensor_value_info("output", TensorProto.FLOAT, [None, 1]))
    onnx.checker.check_model(onnx_model)
    with open(args.out, "wb") as f:
        f.write(onnx_model.SerializeToString())

    meta = {
        "feature_version": 1,
        "feature_names": FEATURE_NAMES,
        "language": args.lang or "all",
        "auc": auc,
        "n_train": int(len(Xtr)),
        "n_test": int(len(Xte)),
        "coefficients": [float(x) for x in model.coef_[0].tolist()],
        "intercept": float(model.intercept_[0]),
    }
    with open(args.meta, "w", encoding="utf-8") as f:
        json.dump(meta, f, ensure_ascii=False, indent=2)

    print(f"trained on {len(X)} rows (lang={args.lang or 'all'})")
    print(f"AUC = {auc:.4f}")
    print(f"model written to {args.out}")
    print(f"meta  written to {args.meta}")


if __name__ == "__main__":
    main()
