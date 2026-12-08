// Package inference defines the model-serving seam of the platform.
//
// The contract is deliberately narrow: offline Python jobs train the ranking
// model and export it to ONNX; the Go service loads that ONNX file and scores
// candidate batches in-process (no network hop, no Python in the hot path).
//
// FeatureVersion and FeatureNames are the shared contract with ml/features.py.
// Changing their order or count is a breaking model change and requires bumping
// FeatureVersion and retraining.
package inference
