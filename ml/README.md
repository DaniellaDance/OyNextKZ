# ML pipeline (Python)

The Go service owns 90% of the system (ingestion, profiles, analytics, API,
logging). Python is used only for the heavy parts: training and exporting the
ranking model and the Kazakh/Russian/English speech model. Both are exported to
ONNX and run inside the Go service for low-latency predictions.

## Ranking model

```bash
cd ml
pip install -r requirements.txt
# Train on synthetic data (smoke test):
python train.py
# Train on real data exported from the platform:
curl -s -H "Authorization: Bearer <analyst-key>" \\
  "http://localhost:8080/v1/analytics/export?lang=kk" > data/kk.ndjson
python train.py --data data/kk.ndjson --lang kk --out models/ranker-kk.onnx
```

Then point the Go service at the model:

```bash
export OYNEXT_ONNX_MODEL=/abs/path/ml/models/ranker-kk.onnx
export OYNEXT_MODEL_WEIGHT=0.4
go run ./cmd/oynext
```

The feature contract lives in `features.py` and `internal/inference/inference.go`
(`FeatureNames` / `FeatureVersion`). Changing the order or count is a breaking
model change: bump `FeatureVersion` and retrain.

## Kazakh language

- The markup engine (`internal/content`) handles both Cyrillic and Latin Kazakh
  scripts (2021 alphabet) and agglutinative suffixes via prefix matching.
- Keyword dictionaries exist for `kk`, `ru` and `en`.
- Speech: `ml/asr/export_onnx.py` emits a starter vocabulary covering the
  Kazakh Cyrillic alphabet (ә, ғ, қ, ң, ө, ұ, ү, һ, і) plus Russian and
  English. Fine-tune Whisper on Kazakh Common Voice, export to ONNX with input
  `audio` (float32 [1, N] at 16 kHz) and output `logits` (float32 [1, T, V]),
  then set `OYNEXT_ASR_MODEL` and `OYNEXT_ASR_VOCAB`.

## Honesty note

No external LLM or pretrained model is bundled. The shipped heuristic scorer
and the unavailable ASR transcriber are honest stand-ins; plug in a trained
ONNX model to enable real personalisation and speech understanding.
