//go:build postgres

// PostgreSQL backend for the state document.
//
// The MVP keeps the whole model.State in one JSONB row, exactly like the JSON
// file backend, so the business packages do not change. A normalised schema
// (tenants, content, events and profiles as separate tables) is a later step;
// this backend only moves the document into a database, so the data survives a
// lost disk and two writers cannot overwrite each other by accident.
//
// The in-memory copy is the working set: Read serves it without a query. Run
// one server process per database row, otherwise two processes will diverge
// until the next restart. Update takes a row lock (SELECT ... FOR UPDATE) so a
// concurrent writer waits instead of silently clobbering the row mid-save.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq" // registers the "postgres" driver

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// PostgresConfig describes the database that holds the state document.
type PostgresConfig struct {
	// DSN is a lib/pq connection string, for example
	// postgres://oynext:oynext@localhost:5432/oynext?sslmode=disable
	DSN string
	// Table holds the single state row. Defaults to "oynext_state".
	Table string
}

// PostgresStore keeps model.State in one JSONB row of a PostgreSQL database.
type PostgresStore struct {
	db    *sql.DB
	table string
	mu    sync.RWMutex
	st    *model.State
}

var _ Backend = (*PostgresStore)(nil)

// validTable keeps the table name safe, because it is interpolated into SQL
// (identifiers cannot be parameters).
var validTable = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// OpenPostgres connects to the database, creates the state table when missing
// and loads the document (or inserts an empty one).
func OpenPostgres(ctx context.Context, cfg PostgresConfig) (*PostgresStore, error) {
	if strings.TrimSpace(cfg.DSN) == "" {
		return nil, errors.New("postgres: empty DSN")
	}
	table := cfg.Table
	if table == "" {
		table = "oynext_state"
	}
	if !validTable.MatchString(table) {
		return nil, fmt.Errorf("postgres: invalid table name %q", table)
	}
	db, err := sql.Open("postgres", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("postgres: open: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	s := &PostgresStore{db: db, table: table, st: NewState()}
	if err := s.load(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *PostgresStore) load(ctx context.Context) error {
	create := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
		id smallint PRIMARY KEY CHECK (id = 1),
		state jsonb NOT NULL,
		updated_at timestamptz NOT NULL DEFAULT now()
	)`, s.table)
	if _, err := s.db.ExecContext(ctx, create); err != nil {
		return fmt.Errorf("postgres: create table: %w", err)
	}
	var raw []byte
	err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT state FROM %s WHERE id = 1`, s.table)).Scan(&raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		doc, err := json.Marshal(s.st)
		if err != nil {
			return fmt.Errorf("postgres: encode initial state: %w", err)
		}
		if _, err := s.db.ExecContext(ctx,
			fmt.Sprintf(`INSERT INTO %s (id, state) VALUES (1, $1)`, s.table), doc); err != nil {
			return fmt.Errorf("postgres: insert initial state: %w", err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("postgres: load state: %w", err)
	}
	loaded := NewState()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return fmt.Errorf("postgres: decode state: %w", err)
	}
	ensureState(loaded)
	s.st = loaded
	return nil
}

// Read runs fn on the in-memory copy under a read lock.
func (s *PostgresStore) Read(fn func(*model.State) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(s.st)
}

// Update runs fn, then saves the document inside a transaction that locks the
// state row until the write commits.
func (s *PostgresStore) Update(fn func(*model.State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.st); err != nil {
		return err
	}
	doc, err := json.Marshal(s.st)
	if err != nil {
		return fmt.Errorf("postgres: encode state: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var raw []byte
	if err := tx.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT state FROM %s WHERE id = 1 FOR UPDATE`, s.table)).Scan(&raw); err != nil {
		return fmt.Errorf("postgres: lock state row: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`UPDATE %s SET state = $1, updated_at = now() WHERE id = 1`, s.table), doc); err != nil {
		return fmt.Errorf("postgres: save state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgres: commit: %w", err)
	}
	return nil
}

// Close releases the connection pool.
func (s *PostgresStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

// Table returns the table that holds the state row.
func (s *PostgresStore) Table() string { return s.table }
