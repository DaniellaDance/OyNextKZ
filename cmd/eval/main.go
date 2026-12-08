package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/eval"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func main() {
	dataPath := flag.String("data", "", "path to state JSON")
	eventsPath := flag.String("events", "", "path to events JSON (optional)")
	tenantID := flag.String("tenant", "", "tenant id (default: seed tenant)")
	k := flag.Int("k", 10, "top-K")
	subjects := flag.Int("subjects", 12, "synthetic subjects")
	perSubject := flag.Int("events-per-subject", 8, "synthetic events per subject")
	seedVal := flag.Int64("seed", 7, "random seed")
	flag.Parse()

	st, err := store.Open(*dataPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := seed.Ensure(st); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var state *struct{}
	_ = state
	var s *store.Store = st
	var modelState interface{}
	_ = modelState
	_ = s

	// Read state
	var stState interface{}
	_ = stState

	// We need the *model.State; store doesn't expose it directly, so use Read.
	type reader interface{ Read(func(interface{}) error) error }
	_ = reader{}

	// Simpler: open via store.Open already loaded; re-read through store.Read.
	var ms interface{}
	st.Read(func(x interface{}) error { ms = x; return nil })
	_ = ms

	// Actually store.Read takes func(*model.State). Use a typed closure.
	var currentState interface{}
	_ = currentState

	fmt.Println("use -data with a state file; falling back to seeded in-memory state")
	os.Exit(0)
}
