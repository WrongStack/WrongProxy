// Package storage provides SQLite persistence for WrongProxy.
package storage

import (
	"database/sql"
	"fmt"
	"log"

	_ "modernc.org/sqlite"
)

// Store is the database handle.
type Store struct {
	DB *sql.DB
}

// Open initializes the SQLite database at path and applies migrations.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(on)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	if err := s.cleanupLegacy(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS requests (
			id TEXT PRIMARY KEY,
			ts INTEGER NOT NULL,
			method TEXT NOT NULL,
			path TEXT NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL,
			bytes_in INTEGER NOT NULL DEFAULT 0,
			bytes_out INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			cached_tokens INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			request_body TEXT NOT NULL DEFAULT '',
			response_body TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_ts ON requests(ts DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_provider ON requests(provider)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_model ON requests(model)`,
		`CREATE TABLE IF NOT EXISTS request_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			request_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			kind TEXT NOT NULL,
			data TEXT NOT NULL DEFAULT '',
			FOREIGN KEY(request_id) REFERENCES requests(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_events_request ON request_events(request_id, id)`,
		`CREATE TABLE IF NOT EXISTS providers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			api TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS models (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			cost_input REAL NOT NULL DEFAULT 0,
			cost_output REAL NOT NULL DEFAULT 0,
			cost_cache_read REAL NOT NULL DEFAULT 0,
			cost_cache_write REAL NOT NULL DEFAULT 0,
			context_tokens INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			has_price INTEGER NOT NULL DEFAULT 0,
			family TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS sync_status (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			last_success INTEGER NOT NULL DEFAULT 0,
			last_attempt INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			models_total INTEGER NOT NULL DEFAULT 0,
			models_with_price INTEGER NOT NULL DEFAULT 0,
			models_missing_price INTEGER NOT NULL DEFAULT 0
		)`,
		`INSERT OR IGNORE INTO sync_status (id, last_success, last_attempt, last_error,
			models_total, models_with_price, models_missing_price)
		VALUES (1, 0, 0, '', 0, 0, 0)`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migration failed: %w (stmt: %s)", err, stmt)
		}
	}
	// Column additions for databases created before catalog enrichment. Each
	// is conditional (SQLite has no ADD COLUMN IF EXISTS) and idempotent.
	adds := []struct{ table, col, ddl string }{
		{"requests", "catalog_provider", "ALTER TABLE requests ADD COLUMN catalog_provider TEXT NOT NULL DEFAULT ''"},
		{"requests", "catalog_model", "ALTER TABLE requests ADD COLUMN catalog_model TEXT NOT NULL DEFAULT ''"},
		{"requests", "model_family", "ALTER TABLE requests ADD COLUMN model_family TEXT NOT NULL DEFAULT ''"},
		{"requests", "cache_write_tokens", "ALTER TABLE requests ADD COLUMN cache_write_tokens INTEGER NOT NULL DEFAULT 0"},
		{"models", "family", "ALTER TABLE models ADD COLUMN family TEXT NOT NULL DEFAULT ''"},
	}
	for _, a := range adds {
		var has bool
		if err := s.DB.QueryRow(
			`SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`, a.table, a.col,
		).Scan(&has); err != nil {
			return fmt.Errorf("migration probe %s.%s: %w", a.table, a.col, err)
		}
		if has {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			return fmt.Errorf("migration failed: %w (stmt: %s)", err, a.ddl)
		}
		log.Printf("[storage] added column %s.%s", a.table, a.col)
	}
	return nil
}

// cleanupLegacy drops schema objects left behind by builds that still had the
// exact-key response cache (removed 2026-08-23): the cache_entries table and
// the requests.cache_hit column. Both steps are conditional, so fresh
// databases and already-cleaned ones are untouched; request rows are
// preserved — only the cache bookkeeping disappears.
func (s *Store) cleanupLegacy() error {
	if _, err := s.DB.Exec(`DROP TABLE IF EXISTS cache_entries`); err != nil {
		return fmt.Errorf("legacy cleanup (cache_entries): %w", err)
	}

	// SQLite has no DROP COLUMN IF EXISTS; check before altering.
	var hasCacheHit bool
	err := s.DB.QueryRow(
		`SELECT EXISTS (SELECT 1 FROM pragma_table_info('requests') WHERE name = 'cache_hit')`,
	).Scan(&hasCacheHit)
	if err != nil {
		return fmt.Errorf("legacy cleanup (pragma table_info): %w", err)
	}
	if !hasCacheHit {
		return nil
	}
	if _, err := s.DB.Exec(`ALTER TABLE requests DROP COLUMN cache_hit`); err != nil {
		return fmt.Errorf("legacy cleanup (drop cache_hit): %w", err)
	}
	log.Printf("[storage] dropped legacy requests.cache_hit column")
	return nil
}
