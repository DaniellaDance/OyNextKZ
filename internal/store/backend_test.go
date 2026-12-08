package store

import (
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// The JSON store is the default backend, so it must satisfy the interface the
// API and the seeder use.
var _ Backend = (*Store)(nil)

func TestBackendInterface(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var b Backend = s
	if err := b.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1", Name: "Via interface"}
		return nil
	}); err != nil {
		t.Fatalf("Update through Backend: %v", err)
	}
	if err := b.Read(func(st *model.State) error {
		if st.Tenants["t1"].Name != "Via interface" {
			t.Errorf("tenant name = %q", st.Tenants["t1"].Name)
		}
		return nil
	}); err != nil {
		t.Fatalf("Read through Backend: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
