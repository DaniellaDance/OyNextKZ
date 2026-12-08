//go:build postgres

package store

import (
	"context"
	"os"
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// TestPostgresBackend runs against a real database. Set OYNEXT_POSTGRES_DSN to
// a reachable database (CI provides one); without it the test is skipped
// because there is nothing to talk to.
func TestPostgresBackend(t *testing.T) {
	dsn := os.Getenv("OYNEXT_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set OYNEXT_POSTGRES_DSN to run the PostgreSQL backend test")
	}
	ctx := context.Background()
	cfg := PostgresConfig{DSN: dsn, Table: "oynext_state_test"}
	s, err := OpenPostgres(ctx, cfg)
	if err != nil {
		t.Fatalf("OpenPostgres: %v", err)
	}
	defer s.Close()

	// Start from an empty document so repeated runs stay deterministic.
	if err := s.Update(func(st *model.State) error {
		*st = *NewState()
		st.Tenants["t1"] = model.Tenant{ID: "t1", Name: "Stored", RetentionDays: 30}
		st.Contents["c1"] = model.Content{ID: "c1", TenantID: "t1", Lang: "kk", Status: model.StatusActive}
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	// A second connection must see the saved document.
	reopened, err := OpenPostgres(ctx, cfg)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	found := false
	if err := reopened.Read(func(st *model.State) error {
		found = st.Tenants["t1"].Name == "Stored" && len(st.Contents) == 1
		return nil
	}); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !found {
		t.Fatal("reopened store did not return the saved state")
	}

	// A failed Update must not change the stored row.
	wantErr := context.Canceled
	if err := reopened.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1", Name: "Broken"}
		return wantErr
	}); err != wantErr {
		t.Fatalf("Update error = %v, want %v", err, wantErr)
	}
	third, err := OpenPostgres(ctx, cfg)
	if err != nil {
		t.Fatalf("third open: %v", err)
	}
	defer third.Close()
	_ = third.Read(func(st *model.State) error {
		if name := st.Tenants["t1"].Name; name == "Broken" {
			t.Error("failed Update was persisted")
		}
		return nil
	})

	// The backend must satisfy the shared contract.
	var _ Backend = third
}

func TestOpenPostgresRejectsBadConfig(t *testing.T) {
	if _, err := OpenPostgres(context.Background(), PostgresConfig{}); err == nil {
		t.Fatal("OpenPostgres accepted an empty DSN")
	}
	if _, err := OpenPostgres(context.Background(), PostgresConfig{DSN: "postgres://x", Table: "bad name"}); err == nil {
		t.Fatal("OpenPostgres accepted an invalid table name")
	}
}
