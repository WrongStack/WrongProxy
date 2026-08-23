package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestInsertAndGetRequest(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	r := &Request{
		ID:               "req-1",
		TS:               1700000000,
		Method:           "POST",
		Path:             "/proxy/api.openai.com/v1/chat/completions",
		Provider:         "openai",
		Model:            "gpt-4o-mini",
		Status:           200,
		BytesIn:          120,
		BytesOut:         240,
		PromptTokens:     17,
		CompletionTokens: 4,
		CachedTokens:     0,
		CostUSD:          0.0012,
		LatencyMS:        420,
		RequestBody:      `{"model":"gpt-4o-mini"}`,
		ResponseBody:     `{"usage":{"prompt_tokens":17}}`,
	}
	if err := s.InsertRequest(ctx, r); err != nil {
		t.Fatalf("InsertRequest: %v", err)
	}
	got, err := s.GetRequest(ctx, "req-1")
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if got.Model != "gpt-4o-mini" || got.PromptTokens != 17 || got.CompletionTokens != 4 || got.CostUSD != 0.0012 {
		t.Errorf("GetRequest mismatch: %+v", got)
	}
}

func TestComputeStats_Aggregates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	rows := []*Request{
		{ID: "r1", TS: 1, Method: "POST", Path: "/p", Provider: "openai", Status: 200,
			PromptTokens: 10, CompletionTokens: 5, CachedTokens: 5, CostUSD: 0.01, LatencyMS: 100},
		{ID: "r2", TS: 2, Method: "POST", Path: "/p", Provider: "openai", Status: 200,
			PromptTokens: 20, CompletionTokens: 10, CostUSD: 0.02, LatencyMS: 200},
		{ID: "r3", TS: 3, Method: "POST", Path: "/p", Provider: "anthropic", Status: 500,
			PromptTokens: 0, CompletionTokens: 0, CostUSD: 0, LatencyMS: 50},
	}
	for _, r := range rows {
		if err := s.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest: %v", err)
		}
	}
	st, err := s.ComputeStats(ctx)
	if err != nil {
		t.Fatalf("ComputeStats: %v", err)
	}
	if st.TotalRequests != 3 {
		t.Errorf("TotalRequests = %d, want 3", st.TotalRequests)
	}
	if st.TotalPrompt != 30 || st.TotalCompletion != 15 {
		t.Errorf("tokens = %d/%d, want 30/15", st.TotalPrompt, st.TotalCompletion)
	}
	if st.TotalCachedTokens != 5 {
		t.Errorf("TotalCachedTokens = %d, want 5 (only r1 reported upstream prompt cache)", st.TotalCachedTokens)
	}
	if st.TotalCost < 0.029 || st.TotalCost > 0.031 {
		t.Errorf("TotalCost = %f, want ~0.03", st.TotalCost)
	}
	if got := st.RequestsByProvider["openai"]; got != 2 {
		t.Errorf("openai count = %d, want 2", got)
	}
	if got := st.RequestsByProvider["anthropic"]; got != 1 {
		t.Errorf("anthropic count = %d, want 1", got)
	}
}

func TestListRequests_FilterByProvider(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	_ = s.InsertRequest(ctx, &Request{ID: "a", TS: 1, Method: "POST", Path: "/p", Provider: "openai", Status: 200})
	_ = s.InsertRequest(ctx, &Request{ID: "b", TS: 2, Method: "POST", Path: "/p", Provider: "anthropic", Status: 200})
	_ = s.InsertRequest(ctx, &Request{ID: "c", TS: 3, Method: "POST", Path: "/p", Provider: "openai", Status: 200})

	rows, err := s.ListRequests(ctx, 100, 0, "openai", "")
	if err != nil {
		t.Fatalf("ListRequests: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("got %d openai rows, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Provider != "openai" {
			t.Errorf("filter leaked: %s", r.Provider)
		}
	}
}

func TestUpsertModels_SetsHasPriceAndCounts(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// 3 models: 2 priced, 1 missing-price (cost_input AND cost_output are zero).
	models := []Model{
		{ID: "openai/gpt-4o-mini", Provider: "openai", Model: "gpt-4o-mini", CostInput: 0.15, CostOutput: 0.60},
		{ID: "anthropic/claude-3-5-sonnet-latest", Provider: "anthropic", Model: "claude-3-5-sonnet-latest", CostInput: 3.0, CostOutput: 15.0},
		{ID: "experimental/unpriced-model", Provider: "experimental", Model: "unpriced-model"}, // 0/0
	}
	if err := s.UpsertModels(ctx, models); err != nil {
		t.Fatalf("UpsertModels: %v", err)
	}

	rows, err := s.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}

	// Verify the HasPrice flag is set correctly per row.
	for _, m := range rows {
		switch m.ID {
		case "openai/gpt-4o-mini", "anthropic/claude-3-5-sonnet-latest":
			if !m.HasPrice {
				t.Errorf("%s HasPrice = false, want true", m.ID)
			}
		case "experimental/unpriced-model":
			if m.HasPrice {
				t.Errorf("%s HasPrice = true, want false", m.ID)
			}
		}
	}

	// Verify SyncStatus counts were recorded.
	st, err := s.LoadSyncStatus(ctx)
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.ModelsTotal != 3 {
		t.Errorf("ModelsTotal = %d, want 3", st.ModelsTotal)
	}
	if st.ModelsWithPrice != 2 {
		t.Errorf("ModelsWithPrice = %d, want 2", st.ModelsWithPrice)
	}
	if st.ModelsMissingPrice != 1 {
		t.Errorf("ModelsMissingPrice = %d, want 1", st.ModelsMissingPrice)
	}
}

func TestSyncStatus_RecordsAttemptAndSuccess(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Initially zero (boot state — no attempt yet).
	st, err := s.LoadSyncStatus(ctx)
	if err != nil {
		t.Fatalf("LoadSyncStatus: %v", err)
	}
	if st.LastAttempt != 0 || st.LastSuccess != 0 || st.LastError != "" {
		t.Errorf("boot state should be zero, got %+v", st)
	}

	// Starting an attempt stamps time but preserves the current error.
	if err := s.RecordSyncStarted(ctx); err != nil {
		t.Fatalf("RecordSyncStarted: %v", err)
	}
	st, _ = s.LoadSyncStatus(ctx)
	if st.LastAttempt == 0 || st.LastError != "" {
		t.Errorf("started attempt status = %+v, want timestamp without error", st)
	}

	// Simulate a failed attempt.
	if err := s.RecordSyncAttempt(ctx, "models.dev fetch: connection refused"); err != nil {
		t.Fatalf("RecordSyncAttempt: %v", err)
	}
	st, _ = s.LoadSyncStatus(ctx)
	if st.LastError != "models.dev fetch: connection refused" {
		t.Errorf("LastError = %q, want connection refused message", st.LastError)
	}
	if st.LastAttempt == 0 {
		t.Errorf("LastAttempt should be set after attempt")
	}
	failedAttempt := st.LastAttempt

	// A retry starts without hiding the still-relevant prior failure.
	if err := s.RecordSyncStarted(ctx); err != nil {
		t.Fatalf("RecordSyncStarted retry: %v", err)
	}
	st, _ = s.LoadSyncStatus(ctx)
	if st.LastError != "models.dev fetch: connection refused" {
		t.Errorf("LastError = %q during retry, want prior failure retained", st.LastError)
	}

	// Simulate a successful follow-up — LastError clears.
	if err := s.RecordSyncSuccess(ctx); err != nil {
		t.Fatalf("RecordSyncSuccess: %v", err)
	}
	st, _ = s.LoadSyncStatus(ctx)
	if st.LastError != "" {
		t.Errorf("LastError = %q after success, want empty", st.LastError)
	}
	if st.LastSuccess < failedAttempt {
		t.Errorf("LastSuccess (%d) should be >= LastAttempt (%d)", st.LastSuccess, failedAttempt)
	}
}

// seedCacheStats seeds priced model rows and request rows exercising the
// pricing-resolution paths of ComputeCacheStats:
//
//   - r-exact:   full enrichment → direct priced row via catalog_model
//   - r-empty:   catalog_model='' + model_family='' → separate "unknown"
//                family group, but pricing still resolves via r.model
//   - r-unknown: model priced nowhere → savings/full-price stay 0
//   - r-sub:     catalog provider itself unpriced (subscription plan, like
//                zai-coding-plan in models.dev) → consensus reference price
//
// Pricing: claude-3-5 = 3.0/15.0/0.3; glm-5.3 direct zai row unpriced,
// consensus across other providers = 1.4/4.4/0.26.
func seedCacheStats(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	if err := s.UpsertModels(ctx, []Model{
		{ID: "anthropic/claude-3-5", Provider: "anthropic", Model: "claude-3-5",
			CostInput: 3.0, CostOutput: 15.0, CostCacheRead: 0.3, CostCacheWrite: 3.75, Family: "claude-sonnet"},
		// Subscription-plan provider: model listed but unpriced.
		{ID: "zai-coding-plan/glm-5.3", Provider: "zai-coding-plan", Model: "glm-5.3", Family: "glm"},
		// The same model priced elsewhere feeds the consensus reference.
		{ID: "opencode-go/glm-5.3", Provider: "opencode-go", Model: "glm-5.3",
			CostInput: 1.4, CostOutput: 4.4, CostCacheRead: 0.26, Family: "glm"},
		{ID: "llmgateway/glm-5.3", Provider: "llmgateway", Model: "glm-5.3",
			CostInput: 1.4, CostOutput: 4.4, CostCacheRead: 0.26, Family: "glm"},
	}); err != nil {
		t.Fatalf("UpsertModels: %v", err)
	}
	rows := []*Request{
		// Direct path: complete enrichment.
		{ID: "r-exact", TS: 4000, Method: "POST", Path: "/proxy/api.anthropic.com/v1/messages",
			Provider: "anthropic", Model: "claude-3-5", CatalogProvider: "anthropic", CatalogModel: "claude-3-5",
			ModelFamily: "claude-sonnet", Status: 200, PromptTokens: 1000, CachedTokens: 400,
			CacheWriteTokens: 200, CompletionTokens: 100, CostUSD: 0.01, LatencyMS: 500},
		// Empty catalog_model + empty family: its OWN "unknown" family group,
		// pricing resolved through the r.model fallback of the direct join.
		{ID: "r-empty", TS: 3000, Method: "POST", Path: "/proxy/api.anthropic.com/v1/messages",
			Provider: "anthropic", Model: "claude-3-5", CatalogProvider: "anthropic", CatalogModel: "",
			ModelFamily: "", Status: 200, PromptTokens: 2000, CachedTokens: 1000,
			CompletionTokens: 500, CostUSD: 0.02, LatencyMS: 800},
		// Model priced nowhere: aggregates survive, savings never invented.
		{ID: "r-unknown", TS: 2000, Method: "POST", Path: "/proxy/relay.example.com/v1/chat/completions",
			Provider: "openai-compatible", Model: "mystery-model", CatalogProvider: "", CatalogModel: "",
			Status: 200, PromptTokens: 500, CachedTokens: 250, CompletionTokens: 50, CostUSD: 0.001, LatencyMS: 300},
		// Subscription provider: own catalog row unpriced → consensus price
		// of the same model across other providers (1.4/4.4/0.26).
		{ID: "r-sub", TS: 1000, Method: "POST", Path: "/proxy/api.z.ai/api/coding/paas/v4/chat/completions",
			Provider: "openai-compatible", Model: "glm-5.3", CatalogProvider: "zai-coding-plan",
			CatalogModel: "glm-5.3", ModelFamily: "glm", Status: 200, PromptTokens: 1_000_000,
			CachedTokens: 500_000, CompletionTokens: 10_000, CostUSD: 0.0, LatencyMS: 900},
	}
	for _, r := range rows {
		if err := s.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest %s: %v", r.ID, err)
		}
	}
}

func TestListRequests_ProviderFilterMatchesDisplayIdentity(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	rows := []*Request{
		// Catalog-resolved row: displayed as "minimax", routed openai-compatible.
		{ID: "r-cat", TS: 3000, Method: "POST", Path: "/proxy/api.minimax.io/anthropic/v1/messages",
			Provider: "openai-compatible", Model: "MiniMax-M3", CatalogProvider: "minimax",
			CatalogModel: "MiniMax-M3", ModelFamily: "minimax", Status: 200},
		// Unresolved row on the same routing provider: displayed openai-compatible.
		{ID: "r-raw", TS: 2000, Method: "POST", Path: "/proxy/relay.example.com/v1/chat/completions",
			Provider: "openai-compatible", Model: "mystery", Status: 200},
		// Canonical provider row.
		{ID: "r-oai", TS: 1000, Method: "POST", Path: "/proxy/api.openai.com/v1/chat/completions",
			Provider: "openai", Model: "gpt-4o", CatalogProvider: "openai", Status: 200},
	}
	for _, r := range rows {
		if err := s.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest %s: %v", r.ID, err)
		}
	}

	// Filtering by the catalog provider returns the catalog-resolved rows,
	// not the routing provider.
	got, err := s.ListRequests(ctx, 10, 0, "minimax", "")
	if err != nil {
		t.Fatalf("ListRequests: %v", err)
	}
	if len(got) != 1 || got[0].ID != "r-cat" {
		t.Errorf("filter minimax = %d rows, want exactly r-cat", len(got))
	}

	// Filtering by the routing provider no longer matches catalog-resolved
	// rows (their display identity is the catalog provider).
	got, err = s.ListRequests(ctx, 10, 0, "openai-compatible", "")
	if err != nil {
		t.Fatalf("ListRequests: %v", err)
	}
	if len(got) != 1 || got[0].ID != "r-raw" {
		t.Errorf("filter openai-compatible = %d rows, want exactly r-raw", len(got))
	}

	// Canonical provider still filters directly.
	got, err = s.ListRequests(ctx, 10, 0, "openai", "")
	if err != nil {
		t.Fatalf("ListRequests: %v", err)
	}
	if len(got) != 1 || got[0].ID != "r-oai" {
		t.Errorf("filter openai = %d rows, want exactly r-oai", len(got))
	}
}

func TestListProviderLabels(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	rows := []*Request{
		{ID: "p1", TS: 5000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "glm-5.3", CatalogProvider: "zai-coding-plan", Status: 200},
		{ID: "p2", TS: 4000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "glm-5.3", CatalogProvider: "zai-coding-plan", Status: 200},
		{ID: "p3", TS: 3000, Method: "POST", Path: "/x", Provider: "openai-compatible",
			Model: "MiniMax-M3", CatalogProvider: "minimax", Status: 200},
		// Model-less probe traffic must not surface as a filterable provider.
		{ID: "p4", TS: 2000, Method: "GET", Path: "/probe", Provider: "openai-compatible", Status: 502},
	}
	for _, r := range rows {
		if err := s.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest %s: %v", r.ID, err)
		}
	}

	labels, err := s.ListProviderLabels(ctx)
	if err != nil {
		t.Fatalf("ListProviderLabels: %v", err)
	}
	if len(labels) != 2 {
		t.Fatalf("labels = %+v, want exactly 2 (zai-coding-plan, minimax)", labels)
	}
	if labels[0].Label != "zai-coding-plan" || labels[0].Count != 2 {
		t.Errorf("first label = %+v, want zai-coding-plan (2) — most frequent first", labels[0])
	}
	if labels[1].Label != "minimax" || labels[1].Count != 1 {
		t.Errorf("second label = %+v, want minimax (1)", labels[1])
	}
}

func TestComputeCacheStats_PriceJoinFallbacks(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedCacheStats(t, s)

	rows, err := s.ComputeCacheStats(ctx, 0)
	if err != nil {
		t.Fatalf("ComputeCacheStats: %v", err)
	}
	byKey := map[string]CacheStatsRow{}
	for _, r := range rows {
		byKey[r.CatalogProvider+"/"+r.Family] = r
	}

	// r-exact: direct pricing on the provider's own priced row.
	anth, ok := byKey["anthropic/claude-sonnet"]
	if !ok {
		t.Fatalf("anthropic/claude-sonnet row missing; got %+v", rows)
	}
	if anth.Requests != 1 || anth.PromptTokens != 1000 || anth.CachedTokens != 400 || anth.CacheWriteTokens != 200 {
		t.Errorf("direct row = %+v", anth)
	}
	if diff := anth.HitRatio - 0.4; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("HitRatio = %v, want 0.4", anth.HitRatio)
	}
	// Savings: 400 × (3.0−0.3)/1M = 0.00108.
	if diff := anth.CacheSavingsUSD - 0.00108; diff > 1e-12 || diff < -1e-12 {
		t.Errorf("CacheSavingsUSD = %v, want 0.00108", anth.CacheSavingsUSD)
	}
	// Full price: (1000×3 + 100×15)/1M = 0.0045.
	if diff := anth.FullPriceCostUSD - 0.0045; diff > 1e-12 || diff < -1e-12 {
		t.Errorf("FullPriceCostUSD = %v, want 0.0045", anth.FullPriceCostUSD)
	}
	if anth.PriceSource == "reference" {
		t.Error("direct priced row must not be flagged reference")
	}

	// r-empty: family missing → own "unknown" group, but the direct join's
	// r.model fallback still resolves pricing.
	emp, ok := byKey["anthropic/unknown"]
	if !ok {
		t.Fatalf("anthropic/unknown row missing; got %+v", rows)
	}
	if emp.Requests != 1 || emp.PromptTokens != 2000 || emp.CachedTokens != 1000 {
		t.Errorf("empty-catalog_model row = %+v", emp)
	}
	// Savings: 1000 × (3.0−0.3)/1M = 0.0027 via the model-name fallback.
	if diff := emp.CacheSavingsUSD - 0.0027; diff > 1e-12 || diff < -1e-12 {
		t.Errorf("fallback savings = %v, want 0.0027", emp.CacheSavingsUSD)
	}
	if diff := emp.FullPriceCostUSD - 0.0135; diff > 1e-12 || diff < -1e-12 {
		t.Errorf("fallback full price = %v, want 0.0135 (2000×3 + 500×15)/1M", emp.FullPriceCostUSD)
	}

	// r-sub: subscription provider unpriced → consensus reference price.
	sub, ok := byKey["zai-coding-plan/glm"]
	if !ok {
		t.Fatalf("zai-coding-plan/glm row missing; got %+v", rows)
	}
	if sub.Requests != 1 || sub.CachedTokens != 500_000 {
		t.Errorf("subscription row = %+v", sub)
	}
	// Savings: 500k × (1.4−0.26)/1M = 0.57 from the consensus triple.
	if diff := sub.CacheSavingsUSD - 0.57; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("reference savings = %v, want 0.57", sub.CacheSavingsUSD)
	}
	// Full price: (1M×1.4 + 10k×4.4)/1M = 1.444.
	if diff := sub.FullPriceCostUSD - 1.444; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("reference full price = %v, want 1.444", sub.FullPriceCostUSD)
	}
	if sub.PriceSource != "reference" {
		t.Errorf("PriceSource = %q, want \"reference\"", sub.PriceSource)
	}

	// r-unknown: priced nowhere → zeros, no reference flag.
	unk, ok := byKey["openai-compatible/unknown"]
	if !ok {
		t.Fatalf("openai-compatible/unknown row missing; got %+v", rows)
	}
	if unk.Requests != 1 || unk.PromptTokens != 500 || unk.CachedTokens != 250 {
		t.Errorf("unknown-model row = %+v", unk)
	}
	if unk.CacheSavingsUSD != 0 || unk.FullPriceCostUSD != 0 || unk.PriceSource != "" {
		t.Errorf("unknown model must not invent pricing: %+v", unk)
	}
	if diff := unk.HitRatio - 0.5; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("HitRatio = %v, want 0.5", unk.HitRatio)
	}
}

func TestComputeCacheStats_HoursCutoff(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedCacheStats(t, s)
	// The seed uses small epoch timestamps (1970); bring the rows into the
	// present so the window semantics are actually under test, then backdate
	// r-unknown by 48h so it alone drops out of a 1h window.
	now := time.Now().Unix()
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE requests SET ts = ?`, now); err != nil {
		t.Fatalf("redate: %v", err)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE requests SET ts = ? WHERE id = 'r-unknown'`, time.Now().Add(-48*time.Hour).Unix()); err != nil {
		t.Fatalf("backdate: %v", err)
	}

	rows, err := s.ComputeCacheStats(ctx, 1)
	if err != nil {
		t.Fatalf("ComputeCacheStats: %v", err)
	}
	for _, r := range rows {
		if r.CatalogProvider == "openai-compatible" {
			t.Errorf("48h-old row leaked into 1h window: %+v", r)
		}
	}
	if len(rows) != 3 {
		t.Errorf("got %d rows in 1h window, want 3 (claude-sonnet, anthropic/unknown, zai/glm)", len(rows))
	}

	// Zero hours = all time: everything returns.
	all, err := s.ComputeCacheStats(ctx, 0)
	if err != nil {
		t.Fatalf("ComputeCacheStats(0): %v", err)
	}
	if len(all) != 4 {
		t.Errorf("got %d rows for all time, want 4", len(all))
	}
}
