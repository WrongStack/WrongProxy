package pricing

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ersinkoc/wrongproxy/internal/capture"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// newTestPricer opens a store in a temp dir and returns a Pricer whose HTTP
// client is pointed at srv instead of the real models.dev. SyncNow hardcodes
// the upstream URL, so the injection happens at the transport level: every
// request is rewritten to the test server regardless of its original URL.
func newTestPricer(t *testing.T, srv *httptest.Server) (*Pricer, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	p := New(store)
	p.client = &http.Client{Transport: rewriteTransport{target: srv}}
	return p, store
}

type rewriteTransport struct{ target *httptest.Server }

func (rt rewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := *r.URL
	u.Scheme = "http"
	u.Host = rt.target.Listener.Addr().String()
	req := r.Clone(r.Context())
	req.URL = &u
	req.Host = u.Host
	return http.DefaultTransport.RoundTrip(req)
}

func serve(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// modelsDevDoc exercises every cost variant models.dev actually emits:
// 4-element array, 2-element array, object form, and a model with no cost at
// all (must still be recorded so the Models page can flag it unpriced).
const modelsDevDoc = `{
  "openai": {"models": {
    "gpt-4o-mini": {"cost": [0.15, 0.60, 0.075, 0.30], "limit": {"context": 128000}},
    "gpt-4o":     {"cost": {"input": 2.5, "output": 10, "cache_read": 1.25, "cache_write": 2.5}, "limit": {"context": 128000}},
    "text-embedding-3-small": {"cost": [0.02, 0.02]}
  }},
  "experimental": {"models": {"unpriced-model": {}}}
}`

func TestSyncNow_DecodesCostVariants(t *testing.T) {
	srv := serve(t, 200, modelsDevDoc)
	p, store := newTestPricer(t, srv)
	ctx := context.Background()

	if err := p.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}

	rows, err := store.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	byID := map[string]storage.Model{}
	for _, m := range rows {
		byID[m.ID] = m
	}
	if len(rows) != 4 {
		t.Fatalf("got %d models, want 4", len(rows))
	}

	// 4-element array form.
	m := byID["openai/gpt-4o-mini"]
	if m.CostInput != 0.15 || m.CostOutput != 0.60 || m.CostCacheRead != 0.075 || m.CostCacheWrite != 0.30 {
		t.Errorf("array-form cost misparsed: %+v", m)
	}
	if m.ContextTokens != 128000 {
		t.Errorf("array-form context = %d, want 128000", m.ContextTokens)
	}

	// Object form.
	m = byID["openai/gpt-4o"]
	if m.CostInput != 2.5 || m.CostOutput != 10 || m.CostCacheRead != 1.25 || m.CostCacheWrite != 2.5 {
		t.Errorf("object-form cost misparsed: %+v", m)
	}

	// 2-element array: cache slots must default to zero.
	m = byID["openai/text-embedding-3-small"]
	if m.CostInput != 0.02 || m.CostOutput != 0.02 || m.CostCacheRead != 0 || m.CostCacheWrite != 0 {
		t.Errorf("2-element array cost misparsed: %+v", m)
	}
	if m.ContextTokens != 0 {
		t.Errorf("absent limit should decode to 0, got %d", m.ContextTokens)
	}

	// No cost at all: recorded, flagged unpriced.
	m = byID["experimental/unpriced-model"]
	if m.CostInput != 0 || m.CostOutput != 0 {
		t.Errorf("null cost should be zero: %+v", m)
	}
	if m.HasPrice {
		t.Error("unpriced model must have HasPrice=false")
	}

	// Sync counters feed the UI SyncBanner.
	st, err := store.LoadSyncStatus(ctx)
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.ModelsTotal != 4 || st.ModelsWithPrice != 3 || st.ModelsMissingPrice != 1 {
		t.Errorf("sync counts = %d/%d/%d, want 4/3/1",
			st.ModelsTotal, st.ModelsWithPrice, st.ModelsMissingPrice)
	}
}

func TestSyncNow_Non200(t *testing.T) {
	srv := serve(t, 503, "try later")
	p, _ := newTestPricer(t, srv)
	err := p.SyncNow(context.Background())
	if err == nil || !strings.Contains(err.Error(), "status 503") {
		t.Fatalf("want status error, got %v", err)
	}
}

func TestSyncNow_MalformedJSON(t *testing.T) {
	srv := serve(t, 200, "<html>not json</html>")
	p, _ := newTestPricer(t, srv)
	err := p.SyncNow(context.Background())
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("want decode error, got %v", err)
	}
}

func TestRunOnce_SuccessRecordsAttemptAndSuccess(t *testing.T) {
	srv := serve(t, http.StatusOK, modelsDevDoc)
	p, store := newTestPricer(t, srv)

	p.runOnce(context.Background())

	st, err := store.LoadSyncStatus(context.Background())
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.LastAttempt == 0 || st.LastSuccess == 0 {
		t.Errorf("successful sync timestamps = attempt:%d success:%d, want both set", st.LastAttempt, st.LastSuccess)
	}
	if st.LastError != "" {
		t.Errorf("LastError = %q after success, want empty", st.LastError)
	}
	if st.ModelsTotal != 4 {
		t.Errorf("ModelsTotal = %d, want 4", st.ModelsTotal)
	}
}

func TestRunOnce_FailureRecordsErrorAndPreservesCatalog(t *testing.T) {
	srv := serve(t, http.StatusServiceUnavailable, "try later")
	p, store := newTestPricer(t, srv)
	ctx := context.Background()
	if err := store.UpsertModels(ctx, []storage.Model{{
		ID: "seed/model", Provider: "seed", Model: "model", CostInput: 1,
	}}); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}

	p.runOnce(ctx)

	st, err := store.LoadSyncStatus(ctx)
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.LastAttempt == 0 {
		t.Error("LastAttempt = 0 after failed sync")
	}
	if !strings.Contains(st.LastError, "status 503") {
		t.Errorf("LastError = %q, want status 503", st.LastError)
	}
	rows, err := store.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "seed/model" {
		t.Errorf("catalog after failure = %+v, want seeded row preserved", rows)
	}
}

func TestSyncNow_EmptyDocResetsCounts(t *testing.T) {
	srv := serve(t, 200, `{}`)
	p, store := newTestPricer(t, srv)
	ctx := context.Background()

	// Seed stale counters from a previous successful sync.
	if err := store.RecordSyncCounts(ctx, 5, 3, 2); err != nil {
		t.Fatalf("seed counts: %v", err)
	}

	err := p.SyncNow(ctx)
	if err == nil || !strings.Contains(err.Error(), "no models") {
		t.Fatalf("want empty-doc error, got %v", err)
	}

	st, err := store.LoadSyncStatus(ctx)
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.ModelsTotal != 0 || st.ModelsWithPrice != 0 || st.ModelsMissingPrice != 0 {
		t.Errorf("counts not reset after empty fetch: %+v", st)
	}
}

// seedPricer returns a Pricer whose store already contains a priced table,
// for Cost-math tests (no HTTP involved).
func seedPricer(t *testing.T) *Pricer {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "cost.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.UpsertModels(context.Background(), []storage.Model{
		{ID: "anthropic/claude-3-5", Provider: "anthropic", Model: "claude-3-5",
			CostInput: 3.0, CostOutput: 15.0, CostCacheRead: 0.3, CostCacheWrite: 3.75},
		{ID: "openai/gpt-4o-mini", Provider: "openai", Model: "gpt-4o-mini",
			CostInput: 0.15, CostOutput: 0.60, CostCacheRead: 0.075, CostCacheWrite: 0.30},
	}); err != nil {
		t.Fatalf("UpsertModels: %v", err)
	}
	return New(store)
}

func TestCost_MathIncludesCachedTokens(t *testing.T) {
	p := seedPricer(t)
	ctx := context.Background()

	// Provider-faithful math: 500k uncached × $3/M + 500k cached × $0.30/M
	// + 200k completion × $15/M = 1.5 + 0.15 + 3.0 = 4.65. Cached tokens are
	// charged at the cache_read rate INSTEAD of full input, not in addition.
	u := &capture.Usage{PromptTokens: 1_000_000, CompletionTokens: 200_000, CachedTokens: 500_000}
	got := p.Cost(ctx, "anthropic", "claude-3-5", u)
	if diff := math.Abs(got - 4.65); diff > 1e-9 {
		t.Errorf("Cost = %v, want 4.65 (uncached+cachedRead+completion)", got)
	}
}

func TestCost_MathCacheWrite(t *testing.T) {
	p := seedPricer(t)
	ctx := context.Background()

	// Anthropic claude-3-5: cache write 3.75/M. 10k write + 10k in + 5k out
	// = 0.0375 + 0.03 + 0.075 = 0.1425.
	u := &capture.Usage{PromptTokens: 10_000, CompletionTokens: 5_000, CacheWriteTokens: 10_000}
	got := p.Cost(ctx, "anthropic", "claude-3-5", u)
	if diff := math.Abs(got - 0.1425); diff > 1e-9 {
		t.Errorf("Cost = %v, want 0.1425 (incl. cache write premium)", got)
	}
}

func TestCostFromUsage_UnpricedCacheReadFallsBackToInput(t *testing.T) {
	// models.dev rows with input priced but no cache_read slot: cached tokens
	// are charged at the full input rate.
	m := &storage.Model{CostInput: 2.0, CostOutput: 4.0}
	u := &capture.Usage{PromptTokens: 1_000_000, CompletionTokens: 0, CachedTokens: 400_000}
	got := CostFromUsage(m, u)
	if diff := math.Abs(got - 2.0); diff > 1e-9 {
		t.Errorf("CostFromUsage = %v, want 2.0 (600k×2 + 400k×2)", got)
	}
}

func TestCacheSavingsUSD(t *testing.T) {
	m := &storage.Model{CostInput: 3.0, CostCacheRead: 0.3}
	u := &capture.Usage{CachedTokens: 1_000_000}
	if got := CacheSavingsUSD(m, u); math.Abs(got-2.7) > 1e-9 {
		t.Errorf("CacheSavingsUSD = %v, want 2.7", got)
	}
	// No savings when cache_read ≥ input.
	m2 := &storage.Model{CostInput: 1.0, CostCacheRead: 1.0}
	if got := CacheSavingsUSD(m2, u); got != 0 {
		t.Errorf("CacheSavingsUSD clamp = %v, want 0", got)
	}
}

func TestCost_MatchesProviderIDAndBareName(t *testing.T) {
	p := seedPricer(t)
	ctx := context.Background()
	u := &capture.Usage{PromptTokens: 1_000_000, CompletionTokens: 0}

	// Provider-prefixed model name (id match path, TrimPrefix dedup).
	if got := p.Cost(ctx, "anthropic", "anthropic/claude-3-5", u); got != 3.0 {
		t.Errorf("id match: Cost = %v, want 3.0", got)
	}
	// Bare model name with a different provider string (m.Model match path).
	if got := p.Cost(ctx, "compat-relay", "claude-3-5", u); got != 3.0 {
		t.Errorf("bare-name match: Cost = %v, want 3.0", got)
	}
}

func TestCost_ZeroCases(t *testing.T) {
	p := seedPricer(t)
	ctx := context.Background()
	u := &capture.Usage{PromptTokens: 1000, CompletionTokens: 1000}

	if got := p.Cost(ctx, "openai", "no-such-model", u); got != 0 {
		t.Errorf("unknown model: Cost = %v, want 0", got)
	}
	if got := p.Cost(ctx, "openai", "", u); got != 0 {
		t.Errorf("empty model: Cost = %v, want 0", got)
	}
	if got := p.Cost(ctx, "openai", "gpt-4o-mini", nil); got != 0 {
		t.Errorf("nil usage: Cost = %v, want 0", got)
	}
}

// TestParseCost pins the decoder for malformed / edge inputs: bad arrays and
// bad objects must yield zero-fields rather than error (sync must survive
// heterogeneous providers).
func TestParseCost_EdgeInputs(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":     ``,
		"null":      `null`,
		"bad-array": `[not, numbers]`,
		"bad-obj":   `{"input": "cheap"}`,
	} {
		c := parseCost(json.RawMessage(raw))
		if c.Input != 0 || c.Output != 0 || c.CacheRead != 0 || c.CacheWrite != 0 {
			t.Errorf("%s: parseCost(%s) = %+v, want zero fields", name, raw, c)
		}
	}
	c := parseCost(json.RawMessage(`[1]`))
	if c.Input != 1 || c.Output != 0 {
		t.Errorf("1-element array: %+v, want Input=1 only", c)
	}
}
