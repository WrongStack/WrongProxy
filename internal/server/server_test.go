package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/ersinkoc/wrongproxy/internal/proxy"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

type refreshFunc func(context.Context) error

func (f refreshFunc) Refresh(ctx context.Context) error { return f(ctx) }

func newTestServer(t *testing.T, refresher ModelRefresher) http.Handler {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	return New(store, proxy.NewHandler(store, nil), refresher, "")
}

func TestModelsSyncSuccess(t *testing.T) {
	var store *storage.Store
	refresher := refreshFunc(func(ctx context.Context) error {
		if err := store.RecordSyncStarted(ctx); err != nil {
			return err
		}
		if err := store.UpsertModels(ctx, []storage.Model{{
			ID: "openai/test", Provider: "openai", Model: "test", CostInput: 1, CostOutput: 2,
		}}); err != nil {
			return err
		}
		return store.RecordSyncSuccess(ctx)
	})

	dir := t.TempDir()
	opened, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer opened.Close()
	store = opened
	h := New(store, proxy.NewHandler(store, nil), refresher, "")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/sync", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		SyncStatus storage.SyncStatus `json:"sync_status"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.SyncStatus.ModelsTotal != 1 || body.SyncStatus.LastSuccess == 0 || body.SyncStatus.LastError != "" {
		t.Errorf("success sync_status = %+v", body.SyncStatus)
	}
}

func TestModelsSyncFailureReturnsStatusAndPreservesCatalog(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.UpsertModels(ctx, []storage.Model{{
		ID: "seed/model", Provider: "seed", Model: "model", CostInput: 1,
	}}); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}
	refresher := refreshFunc(func(ctx context.Context) error {
		if err := store.RecordSyncAttempt(ctx, "models.dev status 503"); err != nil {
			return err
		}
		return errors.New("models.dev status 503")
	})
	h := New(store, proxy.NewHandler(store, nil), refresher, "")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/models/sync", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error      string             `json:"error"`
		SyncStatus storage.SyncStatus `json:"sync_status"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error != "models.dev status 503" || body.SyncStatus.LastError != body.Error {
		t.Errorf("failure response = %+v", body)
	}
	rows, err := store.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "seed/model" {
		t.Errorf("catalog after failure = %+v, want seed preserved", rows)
	}
}

// TestProvidersEndpoint pins the /api/providers contract: distinct display
// identities with counts, empty-store normalization to [] (the handler-level
// nil→[] guard is what the empty branch regression-tests: remove it and
// storage's nil result would decode as JSON null and trip the assertion).
func TestProvidersEndpoint(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	h := New(store, proxy.NewHandler(store, nil), nil, "")

	// Empty store → [] not null.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	// Typed decode: a future field on storage.ProviderLabel must surface as
	// a compile-visible contract here, not be silently dropped.
	var empty struct {
		Providers []storage.ProviderLabel `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if empty.Providers == nil || len(empty.Providers) != 0 {
		t.Errorf("empty providers = %+v, want []", empty.Providers)
	}

	// Seeded: catalog identity wins over routing provider, ordered by count.
	ctx := context.Background()
	seed := []*storage.Request{
		{ID: "s1", TS: 3000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "glm-5.3", CatalogProvider: "zai-coding-plan", Status: 200},
		{ID: "s2", TS: 2000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "glm-5.3", CatalogProvider: "zai-coding-plan", Status: 200},
		{ID: "s3", TS: 1000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "MiniMax-M3", CatalogProvider: "minimax", Status: 200},
	}
	for _, r := range seed {
		if err := store.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest %s: %v", r.ID, err)
		}
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
	var out struct {
		Providers []storage.ProviderLabel `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Providers) != 2 {
		t.Fatalf("providers = %+v, want 2 entries", out.Providers)
	}
	if out.Providers[0].Label != "zai-coding-plan" || out.Providers[0].Count != 2 {
		t.Errorf("first = %+v, want zai-coding-plan/2", out.Providers[0])
	}
	if out.Providers[1].Label != "minimax" || out.Providers[1].Count != 1 {
		t.Errorf("second = %+v, want minimax/1", out.Providers[1])
	}
}

func TestCacheStatsEndpoint(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	// Empty database first: the endpoint must return [] (not null) so the
	// WebUI's rows.map never crashes on a fresh install.
	h := New(store, proxy.NewHandler(store, nil), refreshFunc(func(context.Context) error { return nil }), "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/cache", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var empty struct {
		Rows  []storage.CacheStatsRow `json:"rows"`
		Hours int                     `json:"hours"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&empty); err != nil {
		t.Fatalf("empty: decode: %v", err)
	}
	if empty.Rows == nil || len(empty.Rows) != 0 {
		t.Errorf("empty: rows = %#v, want [] (nil breaks the UI)", empty.Rows)
	}
	if empty.Hours != 0 {
		t.Errorf("empty: hours = %d, want 0 (default all-time)", empty.Hours)
	}

	// Seeded rows: one priced+enriched request → hit ratio and savings flow
	// through the endpoint contract unchanged.
	if err := store.UpsertModels(ctx, []storage.Model{{
		ID: "anthropic/claude-3-5", Provider: "anthropic", Model: "claude-3-5",
		CostInput: 3.0, CostOutput: 15.0, CostCacheRead: 0.3, Family: "claude-sonnet",
	}}); err != nil {
		t.Fatalf("seed models: %v", err)
	}
	if err := store.InsertRequest(ctx, &storage.Request{
		ID: "r1", TS: time.Now().Unix(), Method: "POST", Path: "/proxy/api.anthropic.com/v1/messages",
		Provider: "anthropic", Model: "claude-3-5", CatalogProvider: "anthropic",
		CatalogModel: "claude-3-5", ModelFamily: "claude-sonnet", Status: 200,
		PromptTokens: 1000, CachedTokens: 400, CompletionTokens: 100, CostUSD: 0.01, LatencyMS: 500,
	}); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/cache?hours=24", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("seeded: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var seeded struct {
		Rows  []storage.CacheStatsRow `json:"rows"`
		Hours int                     `json:"hours"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&seeded); err != nil {
		t.Fatalf("seeded: decode: %v", err)
	}
	if seeded.Hours != 24 {
		t.Errorf("seeded: hours = %d, want 24 (echoed from query)", seeded.Hours)
	}
	if len(seeded.Rows) != 1 {
		t.Fatalf("seeded: got %d rows, want 1: %+v", len(seeded.Rows), seeded.Rows)
	}
	r := seeded.Rows[0]
	if r.CatalogProvider != "anthropic" || r.Family != "claude-sonnet" {
		t.Errorf("seeded: grouping = %s/%s, want anthropic/claude-sonnet", r.CatalogProvider, r.Family)
	}
	if diff := r.HitRatio - 0.4; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("seeded: HitRatio = %v, want 0.4", r.HitRatio)
	}
	// 400 cached × (3.0 − 0.3)/1M = 0.00108.
	if diff := r.CacheSavingsUSD - 0.00108; diff > 1e-12 || diff < -1e-12 {
		t.Errorf("seeded: CacheSavingsUSD = %v, want 0.00108", r.CacheSavingsUSD)
	}
}
