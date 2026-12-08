package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func TestMemoryStoreReadUpdate(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.Path() != "" {
		t.Fatalf("Path() = %q, want empty for an in-memory store", s.Path())
	}
	if err := s.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1", Name: "Tenant"}
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	var name string
	if err := s.Read(func(st *model.State) error {
		name = st.Tenants["t1"].Name
		return nil
	}); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if name != "Tenant" {
		t.Fatalf("tenant name = %q, want Tenant", name)
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1", Name: "Saved", RetentionDays: 30}
		st.Contents["c1"] = model.Content{ID: "c1", TenantID: "t1", Lang: "kk", Title: "Материал"}
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("state file mode = %o, want 600", perm)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := again.Read(func(st *model.State) error {
		if len(st.Tenants) != 1 || st.Tenants["t1"].Name != "Saved" {
			t.Errorf("tenants after reopen = %+v", st.Tenants)
		}
		if st.Contents["c1"].Title != "Материал" {
			t.Errorf("content title = %q", st.Contents["c1"].Title)
		}
		return nil
	}); err != nil {
		t.Fatalf("Read: %v", err)
	}
}

func TestOpenRepairsPartialState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	// A hand-edited file with nothing but tenants: every other map is nil.
	if err := os.WriteFile(path, []byte(`{"tenants":{"t1":{"id":"t1","name":"T"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_ = s.Read(func(st *model.State) error {
		if st.Version != 1 {
			t.Errorf("Version = %d, want 1", st.Version)
		}
		if st.Tokens == nil || st.Contents == nil || st.Profiles == nil || st.Daily == nil || st.SeenEvents == nil {
			t.Error("Open did not fill the missing maps")
		}
		return nil
	})
}

func TestOpenBadJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("Open accepted a broken JSON file")
	}
}

func TestUpdateErrorKeepsState(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	wantErr := os.ErrInvalid
	if err := s.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1"}
		return wantErr
	}); err != wantErr {
		t.Fatalf("Update error = %v, want %v", err, wantErr)
	}
	// The mutate is not rolled back, but a failed save must not report success.
	if err := s.Update(func(*model.State) error { return nil }); err != nil {
		t.Fatalf("Update after failure: %v", err)
	}
}

func TestPruneDropsOldBuckets(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	oldDay := now.AddDate(0, 0, -10).Format("2006-01-02")
	newDay := now.Format("2006-01-02")
	if err := s.Update(func(st *model.State) error {
		st.Tenants["t1"] = model.Tenant{ID: "t1", RetentionDays: 3}
		st.Daily[model.DailyKey("t1", oldDay, "ru")] = model.DailyStat{TenantID: "t1", Day: oldDay, Lang: "ru"}
		st.Daily[model.DailyKey("t1", newDay, "ru")] = model.DailyStat{TenantID: "t1", Day: newDay, Lang: "ru"}
		st.SeenEvents["old"] = now.Add(-7 * time.Hour).UnixNano()
		st.SeenEvents["new"] = now.Add(-time.Minute).UnixNano()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(now); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	_ = s.Read(func(st *model.State) error {
		if _, ok := st.Daily[model.DailyKey("t1", oldDay, "ru")]; ok {
			t.Error("old daily bucket survived Prune")
		}
		if _, ok := st.Daily[model.DailyKey("t1", newDay, "ru")]; !ok {
			t.Error("fresh daily bucket was pruned")
		}
		if _, ok := st.SeenEvents["old"]; ok {
			t.Error("old dedupe entry survived Prune")
		}
		if _, ok := st.SeenEvents["new"]; !ok {
			t.Error("fresh dedupe entry was pruned")
		}
		return nil
	})
}

func TestConcurrentAccess(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Update(func(st *model.State) error {
				st.Contents["c"] = model.Content{ID: "c", Views: st.Contents["c"].Views + 1}
				return nil
			})
			_ = s.Read(func(*model.State) error { return nil })
		}()
	}
	wg.Wait()
	_ = s.Read(func(st *model.State) error {
		if st.Contents["c"].Views != 8 {
			t.Errorf("Views = %d, want 8", st.Contents["c"].Views)
		}
		return nil
	})
}

func TestSavedStateIsValidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *model.State) error {
		st.Profiles[model.SubjectKey("t1", "u1")] = model.Profile{TenantID: "t1", SubjectID: "u1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state model.State
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("saved file is not valid JSON: %v", err)
	}
	if len(state.Profiles) != 1 {
		t.Fatalf("profiles in file = %d, want 1", len(state.Profiles))
	}
}
