package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// legacyDDL mirrors the pre-2026-08-23 schema: requests carried a cache_hit
// column and the exact-key response cache lived in cache_entries.
const legacyDDL = `
CREATE TABLE requests (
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
	cache_hit INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	request_body TEXT NOT NULL DEFAULT '',
	response_body TEXT NOT NULL DEFAULT ''
);
CREATE TABLE cache_entries (
	key TEXT PRIMARY KEY,
	model TEXT NOT NULL,
	provider TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	hits INTEGER NOT NULL DEFAULT 0,
	response_body TEXT NOT NULL,
	status INTEGER NOT NULL DEFAULT 200,
	content_type TEXT NOT NULL DEFAULT 'application/json'
);
INSERT INTO requests (id, ts, method, path, provider, model, status,
	bytes_in, bytes_out, prompt_tokens, completion_tokens, cached_tokens,
	cost_usd, latency_ms, cache_hit, error, request_body, response_body)
VALUES ('legacy-1', 1700000000, 'POST', '/proxy/api.openai.com/v1/chat/completions',
	'openai', 'gpt-4o-mini', 200, 120, 240, 17, 4, 0, 0.0012, 420, 1, '',
	'{"model":"gpt-4o-mini"}', '{"usage":{"prompt_tokens":17}}');
INSERT INTO cache_entries (key, model, provider, created_at, hits, response_body)
VALUES ('openai|gpt-4o-mini|deadbeef|j', 'gpt-4o-mini', 'openai', 1700000000, 3, '{}');
`

// TestOpen_DropsLegacyCacheObjects proves storage.Open upgrades an existing
// database written by the cached build: cache_entries and requests.cache_hit
// disappear, request rows survive intact, and the row stays readable through
// the current (17-column) scan path.
func TestOpen_DropsLegacyCacheObjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	// Build the legacy database exactly as the old binary would have left it.
	ldb, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	if _, err := ldb.Exec(legacyDDL); err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := ldb.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	// Reopen through storage.Open — runs migrate + cleanupLegacy.
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open on legacy db: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var cacheTable int
	if err := s.DB.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='cache_entries'`,
	).Scan(&cacheTable); err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	if cacheTable != 0 {
		t.Error("cache_entries table still present after Open")
	}

	var cacheHitCols int
	if err := s.DB.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info('requests') WHERE name='cache_hit'`,
	).Scan(&cacheHitCols); err != nil {
		t.Fatalf("pragma_table_info: %v", err)
	}
	if cacheHitCols != 0 {
		t.Error("requests.cache_hit column still present after Open")
	}

	// The legacy row must survive and read cleanly through the current schema.
	got, err := s.GetRequest(context.Background(), "legacy-1")
	if err != nil {
		t.Fatalf("GetRequest after cleanup: %v", err)
	}
	if got.PromptTokens != 17 || got.CompletionTokens != 4 || got.CostUSD != 0.0012 || got.LatencyMS != 420 {
		t.Errorf("legacy row corrupted by cleanup: %+v", got)
	}

	// Reopening a cleaned database must be a no-op, not an error.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open (idempotence): %v", err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	var cacheHitCols2 int
	if err := s2.DB.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info('requests') WHERE name='cache_hit'`,
	).Scan(&cacheHitCols2); err != nil {
		t.Fatalf("pragma_table_info (2nd open): %v", err)
	}
	if cacheHitCols2 != 0 {
		t.Error("second Open re-detected cache_hit — cleanup not idempotent")
	}
}
