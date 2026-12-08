// Command eval runs the offline evaluation harness for the OyNext recommendation
// pipeline and reports NDCG@K and MRR for a candidate scorer against a baseline.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/eval"
	"github.com/DaniellaDance/OyNextKZ/internal/inference"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func main() {
	dataPath := flag.String("data", "", "path to state JSON (empty = in-memory seeded)")
	eventsPath := flag.String("events", "", "path to logged events JSON")
	k := flag.Int("k", 10, "K for NDCG@K and MRR")
	train := flag.Float64("train", 0.8, "train ratio per subject")
	tenant := flag.String("tenant", seed.TenantID, "tenant id")
	subjects := flag.Int("subjects", 40, "synthetic subjects when no events file")
	eventsPerSubject := flag.Int("events-per-subject", 15, "synthetic events per subject")
	seedVal := flag.Int64("seed", 42, "rng seed for synthetic data")
	out := flag.String("out", "", "write JSON report to this path")
	flag.Parse()

	st, err := store.Open(*dataPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open store: %v\n", err)
		os.Exit(1)
	}
	if *dataPath == "" {
		if _, err := seed.Ensure(st); err != nil {
			fmt.Fprintf(os.Stderr, "seed: %v\n", err)
			os.Exit(1)
		}
	}

	var state *model.State
	if err := st.Read(func(s *model.State) error { state = s; return nil }); err != nil {
		fmt.Fprintf(os.Stderr, "state: %v\n", err)
		os.Exit(1)
	}

	evs, err := loadEvents(*eventsPath, st, state, *tenant, *subjects, *eventsPerSubject, *seedVal)
	if err != nil {
		fmt.Fprintf(os.Stderr, "events: %v\n", err)
		os.Exit(1)
	}

	now := time.Now().UTC()
	report, err := eval.Evaluate(context.Background(), state, evs, eval.Config{
		TenantID:    *tenant,
		K:           *k,
		TrainRatio:  *train,
		Candidate:   inference.Heuristic(),
		Baseline:    nil,
		ModelWeight: 0.4,
		Now:         now,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "eval: %v\n", err)
		os.Exit(1)
	}

	b, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(b))
	if *out != "" {
		if err := os.WriteFile(*out, b, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write out: %v\n", err)
			os.Exit(1)
		}
	}
}

func loadEvents(path string, st *store.Store, state *model.State, tenant string, subjects, eps int, seedVal int64) ([]model.Event, error) {
	if path != "" {
		return eval.LoadEvents(path)
	}
	return eval.SyntheticEvents(state, tenant, subjects, eps, seedVal, time.Now().UTC()), nil
}
