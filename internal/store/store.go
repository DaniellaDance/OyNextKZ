// Package store implements the MVP persistence layer: a single JSON document
// guarded by an RWMutex and written atomically (temp file + rename).
//
// The API is intentionally transactional (Read/Update) so the storage can later
// be replaced by PostgreSQL/ClickHouse without touching business packages.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// Backend is the persistence contract of the service.
//
// Read runs fn under a read lock; fn must not keep the state pointer after it
// returns. Update runs fn under a write lock and persists the state before it
// returns. A backend must make Update atomic: if the save fails, the previous
// document stays and the error is returned.
//
// The JSON document store is the default. A PostgreSQL implementation lives
// behind the `postgres` build tag (see postgres.go and docs/STORAGE.md).
type Backend interface {
	Read(fn func(*model.State) error) error
	Update(fn func(*model.State) error) error
	Close() error
}

// Store is a concurrency-safe JSON document store.
type Store struct {
	mu   sync.RWMutex
	path string
	st   *model.State
}

// NewState returns an initialised empty state.
func NewState() *model.State {
	return &model.State{
		Version:     1,
		Tenants:     map[string]model.Tenant{},
		Tokens:      map[string]model.Token{},
		Users:       map[string]model.User{},
		Consents:    map[string]model.Consent{},
		Contents:    map[string]model.Content{},
		Profiles:    map[string]model.Profile{},
		Rules:       map[string]model.Rule{},
		Experiments: map[string]model.Experiment{},
		Daily:       map[string]model.DailyStat{},
		ExpBuckets:  map[string]model.ExperimentBucket{},
		SeenEvents:  map[string]int64{},
	}
}

// Open loads the state from path. A missing file yields an empty state; an empty
// path keeps the store purely in memory (used by tests).
func Open(path string) (*Store, error) {
	s := &Store{path: path, st: NewState()}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, s.st); err != nil {
		return nil, fmt.Errorf("decode state: %w", err)
	}
	s.ensure()
	return s, nil
}

// ensure fills maps that older files or hand-edited JSON may lack, and repairs
// nil nested maps.
func (s *Store) ensure() { ensureState(s.st) }

// ensureState fills maps that older files or hand-edited JSON may lack, and
// repairs nil nested maps.
func ensureState(st *model.State) {
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Tenants == nil {
		st.Tenants = map[string]model.Tenant{}
	}
	if st.Tokens == nil {
		st.Tokens = map[string]model.Token{}
	}
	if st.Users == nil {
		st.Users = map[string]model.User{}
	}
	if st.Consents == nil {
		st.Consents = map[string]model.Consent{}
	}
	if st.Contents == nil {
		st.Contents = map[string]model.Content{}
	}
	if st.Profiles == nil {
		st.Profiles = map[string]model.Profile{}
	}
	if st.Rules == nil {
		st.Rules = map[string]model.Rule{}
	}
	if st.Experiments == nil {
		st.Experiments = map[string]model.Experiment{}
	}
	if st.Daily == nil {
		st.Daily = map[string]model.DailyStat{}
	}
	if st.ExpBuckets == nil {
		st.ExpBuckets = map[string]model.ExperimentBucket{}
	}
	if st.SeenEvents == nil {
		st.SeenEvents = map[string]int64{}
	}
	for k, v := range st.Daily {
		if v.Subjects == nil {
			v.Subjects = map[string]bool{}
			st.Daily[k] = v
		}
	}
	for k, v := range st.ExpBuckets {
		if v.Subjects == nil {
			v.Subjects = map[string]bool{}
			st.ExpBuckets[k] = v
		}
	}
	for k, v := range st.Profiles {
		if v.TopicAffinity == nil {
			v.TopicAffinity = map[string]float64{}
		}
		if v.TypeAffinity == nil {
			v.TypeAffinity = map[string]float64{}
		}
		if v.ContentAffinity == nil {
			v.ContentAffinity = map[string]float64{}
		}
		st.Profiles[k] = v
	}
}

// Prune drops data older than each tenant's retention window: daily stats and
// seen-event dedupe entries. Content, profiles and rules are never pruned here;
// profile deletion is handled by the privacy flow. now is the reference time.
func (s *Store) Prune(now time.Time) error {
	return s.Update(func(st *model.State) error {
		for key, d := range st.Daily {
			tenant, ok := st.Tenants[d.TenantID]
			if !ok || tenant.RetentionDays <= 0 {
				continue
			}
			cutoff := now.AddDate(0, 0, -tenant.RetentionDays).Format("2006-01-02")
			if d.Day < cutoff {
				delete(st.Daily, key)
			}
		}
		// Prune dedupe entries older than the default window.
		cutoffNano := now.Add(-6 * time.Hour).UnixNano()
		for id, at := range st.SeenEvents {
			if at < cutoffNano {
				delete(st.SeenEvents, id)
			}
		}
		return nil
	})
}

// Path returns the backing file path ("" for in-memory stores).
func (s *Store) Path() string { return s.path }

// Close releases resources. The JSON store keeps no handles, so Close is a
// no-op that exists to satisfy Backend.
func (s *Store) Close() error { return nil }

// Read runs fn under a read lock. fn must not retain references to the state.
func (s *Store) Read(fn func(*model.State) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(s.st)
}

// Update runs fn under a write lock and persists the state when fn succeeds.
func (s *Store) Update(fn func(*model.State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.st); err != nil {
		return err
	}
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".oynext-*.json")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(name, s.path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	return nil
}
