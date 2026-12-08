package eval

import (
	"context"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func TestSyntheticEvaluate(t *testing.T) {
	st, _ := store.Open("")
	st.Update(func(s *model.State) error {
		// minimal active content
		s.Tenants["t"] = model.Tenant{ID: "t", Name: "t"}
		for i := 0; i < 20; i++ {
			s.Contents["c"+itoa(i)] = model.Content{ID: "c" + itoa(i), TenantID: "t", Title: "title " + itoa(i), Body: "body " + itoa(i), Lang: "ru", Status: model.StatusActive}
		}
		return nil
	})
	evs := SyntheticEvents(st.ReadState(), "t", 12, 8, 1, time.Now().UTC())
	cfg := DefaultConfig()
	cfg.TenantID = "t"
	cfg.Candidate = nil
	rep, err := Evaluate(context.Background(), st.ReadState(), evs, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Candidate.Subjects == 0 {
		t.Fatal("no subjects evaluated")
	}
	if rep.K != 10 {
		t.Fatalf("k=%d", rep.K)
	}
}

func (s *store.Store) ReadState() *model.State {
	var out *model.State
	s.Read(func(st *model.State) error { out = st; return nil })
	return out
}

func itoa(i int) string {
	return "" + string(rune('0'+i%10)) // crude but fine for tests? 
}
