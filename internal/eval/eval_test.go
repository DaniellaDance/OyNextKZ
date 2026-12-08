package eval

import (
	"context"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/recommend"
	"github.com/DaniellaDance/OyNextKZ/internal/seed"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func TestNDCGPerfect(t *testing.T) {
	truth := map[string]float64{"a": 3, "b": 2}
	items := []recommend.Item{{ContentID: "a"}, {ContentID: "b"}}
	got := ndcgAtK(items, truth, 2)
	if got < 0.999 {
		t.Fatalf("expected ~1.0, got %f", got)
	}
}

func TestNDCGZero(t *testing.T) {
	truth := map[string]float64{"a": 3}
	items := []recommend.Item{{ContentID: "x"}, {ContentID: "y"}}
	got := ndcgAtK(items, truth, 2)
	if got != 0 {
		t.Fatalf("expected 0, got %f", got)
	}
}

func TestMRR(t *testing.T) {
	truth := map[string]float64{"b": 1}
	items := []recommend.Item{{ContentID: "x"}, {ContentID: "b"}}
	got := mrrAtK(items, truth, 2)
	if got != 0.5 {
		t.Fatalf("expected 0.5, got %f", got)
	}
}

func TestEvaluateEndToEnd(t *testing.T) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Ensure(st); err != nil {
		t.Fatal(err)
	}
	var state *model.State
	if err := st.Read(func(s *model.State) error { state = s; return nil }); err != nil {
		t.Fatal(err)
	}
	evs := SyntheticEvents(state, seed.TenantID, 10, 8, 7, time.Now().UTC())
	report, err := Evaluate(context.Background(), state, evs, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if report.Candidate.Subjects == 0 {
		t.Fatal("expected subjects")
	}
	if report.K != 10 {
		t.Fatalf("k mismatch: %d", report.K)
	}
}
