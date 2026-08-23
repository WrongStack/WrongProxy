package catalog

import (
	"context"
	"testing"

	"github.com/ersinkoc/wrongproxy/internal/storage"
)

func testSnapshot() *Snapshot {
	providers := []ProviderInfo{
		{ID: "zai-org", Name: "Z.AI", API: "https://api.z.ai/paas/v4"},
		{ID: "deepseek", Name: "DeepSeek", API: "https://api.deepseek.com"},
		{ID: "openrouter", Name: "OpenRouter", API: "https://openrouter.ai/api/v1"},
	}
	models := []ModelInfo{
		{ID: "openai/gpt-4o", Provider: "openai", Model: "gpt-4o", Family: "gpt"},
		{ID: "openai/gpt-4o-mini", Provider: "openai", Model: "gpt-4o-mini", Family: "gpt"},
		// Only the dated key exists — undated request names must fall back to it.
		{ID: "anthropic/claude-sonnet-4-5-20250929", Provider: "anthropic", Model: "claude-sonnet-4-5-20250929", Family: "claude-sonnet"},
		{ID: "zai-org/glm-5.1", Provider: "zai-org", Model: "glm-5.1", Family: "glm"},
		{ID: "openrouter/openai/gpt-4o", Provider: "openrouter", Model: "openai/gpt-4o", Family: "gpt"},
	}
	return NewSnapshot(providers, models)
}

// Full request URLs must match base URLs with path prefixes; the remainder of
// the request path beyond the base is the point of the match.
func TestMatchURL_BaseVsFullPath(t *testing.T) {
	s := testSnapshot()
	cases := []struct {
		host, path, want string
	}{
		{"api.openai.com", "/v1/chat/completions", "openai"},
		{"api.anthropic.com", "/v1/messages", "anthropic"},
		{"generativelanguage.googleapis.com", "/v1beta/models/gemini-2.0:generateContent", "google"},
		{"api.z.ai", "/paas/v4/chat/completions", "zai-org"},
		{"api.deepseek.com", "/chat/completions", "deepseek"},
		{"openrouter.ai", "/api/v1/chat/completions", "openrouter"},
		// Base URL is a prefix, not a substring: unrelated paths on the same
		// host don't match.
		{"api.z.ai", "/other/endpoint", ""},
		{"unknown.example.com", "/v1/x", ""},
	}
	for _, c := range cases {
		if got := s.MatchURL(c.host, c.path); got != c.want {
			t.Errorf("MatchURL(%s, %s) = %q, want %q", c.host, c.path, got, c.want)
		}
	}
}

func TestResolveModel(t *testing.T) {
	s := testSnapshot()
	// Exact.
	if m, ok := s.ResolveModel("openai", "gpt-4o"); !ok || m.Model != "gpt-4o" || m.Family != "gpt" {
		t.Errorf("exact: %+v ok=%v", m, ok)
	}
	// Date-suffixed request name → exact dated catalog key.
	if m, ok := s.ResolveModel("anthropic", "claude-sonnet-4-5-20250929"); !ok || m.Model != "claude-sonnet-4-5-20250929" {
		t.Errorf("date exact: %+v ok=%v", m, ok)
	}
	// Wrong date → stripped, falls back to the dated catalog key.
	if m, ok := s.ResolveModel("anthropic", "claude-sonnet-4-5-20250101"); !ok || m.Model != "claude-sonnet-4-5-20250929" {
		t.Errorf("date → dated fallback: %+v ok=%v", m, ok)
	}
	// Undated request name → dated catalog key.
	if m, ok := s.ResolveModel("anthropic", "claude-sonnet-4-5"); !ok || m.Model != "claude-sonnet-4-5-20250929" {
		t.Errorf("undated → dated: %+v ok=%v", m, ok)
	}
	// "gpt-4o" must NOT resolve to "gpt-4o-mini", and a made-up variant
	// ("glm-5", "gpt-4o-9999-latest") must be an honest miss — never a fuzzy
	// prefix match to a different model.
	if _, ok := s.ResolveModel("zai-org", "glm-5"); ok {
		t.Error("glm-5 should not fuzzy-resolve to glm-5.1")
	}
	if _, ok := s.ResolveModel("openai", "gpt-4o-9999-latest"); ok {
		t.Error("gpt-4o-9999-latest should not resolve")
	}
	// Aggregator: request model "openai/gpt-4o" via openrouter host.
	if m, ok := s.ResolveModel("openrouter", "openai/gpt-4o"); !ok || m.Model != "openai/gpt-4o" {
		t.Errorf("aggregator key: %+v ok=%v", m, ok)
	}
	// Aggregator: bare base under the aggregator provider.
	if m, ok := s.ResolveModel("openrouter", "gpt-4o"); !ok || m.Model != "openai/gpt-4o" {
		t.Errorf("aggregator bare: %+v ok=%v", m, ok)
	}
	// Unknown model.
	if _, ok := s.ResolveModel("openai", "nope"); ok {
		t.Error("unknown model resolved")
	}
	// Cross-provider fallback: the provider's own slice doesn't list the
	// model, but another provider's slice does — family comes from there
	// instead of staying unknown (live case: minimax relaying gpt-5.6-terra,
	// zai relaying MiniMax-M3).
	if m, ok := s.ResolveModel("deepseek", "gpt-4o"); !ok || m.Model != "gpt-4o" || m.Family != "gpt" {
		t.Errorf("ResolveModel(deepseek, gpt-4o) = %+v, %v; want cross-provider family \"gpt\"", m, ok)
	}
	// Cross-provider fallback is still exact: a made-up variant must not
	// resolve through another provider's listing either.
	if _, ok := s.ResolveModel("deepseek", "gpt-4o-9999-latest"); ok {
		t.Error("ResolveModel(deepseek, gpt-4o-9999-latest) should miss")
	}
}

func TestFamilyFor_DeriveFallback(t *testing.T) {
	cases := map[string]string{
		"glm-5.2":          "glm",
		"claude-sonnet-4-5": "claude-sonnet",
		"gemini-3-pro":     "gemini",
		"gpt-4o-mini":      "gpt",
		"qwen3.5-35b-a3b":  "qwen3.5",
		"kimi-k2.7-code":   "kimi",
	}
	for in, want := range cases {
		if got := DeriveFamily(in); got != want {
			t.Errorf("DeriveFamily(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackfill(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.UpsertProviders(ctx, []storage.Provider{
		{ID: "zai-org", Name: "Z.AI", API: "https://api.z.ai/paas/v4"},
	}); err != nil {
		t.Fatalf("UpsertProviders: %v", err)
	}
	if err := store.UpsertModels(ctx, []storage.Model{
		{ID: "zai-org/glm-5.1", Provider: "zai-org", Model: "glm-5.1", Family: "glm"},
		{ID: "openai/gpt-4o", Provider: "openai", Model: "gpt-4o", Family: "gpt"},
	}); err != nil {
		t.Fatalf("UpsertModels: %v", err)
	}

	rows := []*storage.Request{
		{ID: "r1", TS: 3, Method: "POST", Path: "/proxy/api.z.ai/paas/v4/chat/completions",
			Provider: "openai-compatible", Model: "glm-5.1", Status: 200, PromptTokens: 100, CachedTokens: 60},
		{ID: "r2", TS: 2, Method: "POST", Path: "/proxy/api.openai.com/v1/chat/completions",
			Provider: "openai", Model: "gpt-4o", Status: 200, PromptTokens: 50, CachedTokens: 0},
		{ID: "r3", TS: 1, Method: "POST", Path: "/proxy/unknown.example.com/v1/x",
			Provider: "openai-compatible", Model: "mystery", Status: 200},
	}
	for _, r := range rows {
		if err := store.InsertRequest(ctx, r); err != nil {
			t.Fatalf("InsertRequest: %v", err)
		}
	}

	r := NewResolver(store)
	n, err := r.Backfill(ctx, store)
	if err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if n != 2 {
		t.Errorf("backfilled %d rows, want 2 (r3 has no match)", n)
	}

	r1, _ := store.GetRequest(ctx, "r1")
	if r1.CatalogProvider != "zai-org" || r1.CatalogModel != "glm-5.1" || r1.ModelFamily != "glm" {
		t.Errorf("r1 enrichment: %+v", r1)
	}
	r2, _ := store.GetRequest(ctx, "r2")
	if r2.CatalogProvider != "openai" || r2.ModelFamily != "gpt" {
		t.Errorf("r2 enrichment: %+v", r2)
	}
	// Idempotent: second run issues zero updates.
	n2, err := r.Backfill(ctx, store)
	if err != nil {
		t.Fatalf("Backfill 2: %v", err)
	}
	if n2 != 0 {
		t.Errorf("second backfill updated %d rows, want 0", n2)
	}
}

func TestBackfill_RepairsUsageFromStoredBodies(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.UpsertProviders(ctx, []storage.Provider{
		{ID: "zai-coding-plan", Name: "Z.AI Coding", API: "https://api.z.ai/api/coding/paas/v4"},
	}); err != nil {
		t.Fatalf("UpsertProviders: %v", err)
	}
	if err := store.UpsertModels(ctx, []storage.Model{
		{ID: "zai-coding-plan/glm-5.3", Provider: "zai-coding-plan", Model: "glm-5.3", Family: "glm"},
	}); err != nil {
		t.Fatalf("UpsertModels: %v", err)
	}

	// A row captured by the OLD extractor: catalog enrichment present (so the
	// enrichment branch skips) but cached_tokens=0 even though the stored SSE
	// tail still carries the usage frame with cached tokens.
	sse := "data: {\"choices\":[]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":346909,\"completion_tokens\":1094,\"total_tokens\":348003,\"prompt_tokens_details\":{\"cached_tokens\":345024}}}\n\n" +
		"data: [DONE]\n\n"
	row := &storage.Request{
		ID: "old-1", TS: 100, Method: "POST", Path: "/proxy/api.z.ai/api/coding/paas/v4/chat/completions",
		Provider: "openai-compatible", Model: "glm-5.3", CatalogProvider: "zai-coding-plan",
		CatalogModel: "glm-5.3", ModelFamily: "glm", Status: 200,
		PromptTokens: 346909, CompletionTokens: 1094, CachedTokens: 0, ResponseBody: sse,
	}
	if err := store.InsertRequest(ctx, row); err != nil {
		t.Fatalf("InsertRequest: %v", err)
	}

	r := NewResolver(store)
	n, err := r.Backfill(ctx, store)
	if err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if n != 1 {
		t.Fatalf("backfilled %d rows, want 1 (usage repair only)", n)
	}
	got, err := store.GetRequest(ctx, "old-1")
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if got.CachedTokens != 345024 {
		t.Errorf("CachedTokens = %d, want 345024 (repaired from stored SSE)", got.CachedTokens)
	}
	if got.PromptTokens != 346909 || got.CompletionTokens != 1094 {
		t.Errorf("tokens = %d/%d, want unchanged 346909/1094", got.PromptTokens, got.CompletionTokens)
	}
	// Idempotent: second run finds nothing left to repair.
	n2, err := r.Backfill(ctx, store)
	if err != nil || n2 != 0 {
		t.Errorf("second backfill = %d (%v), want 0", n2, err)
	}
}
