package capture

import "testing"

func TestEstimateTokens(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"hi", 1},               // 2/4 + 1 = 1
		{"hello world", 3},      // 11/4 + 1 = 2 + 1 = 3
		{string(make([]byte, 400)), 101}, // 400/4 + 1 = 101
	}
	for _, c := range cases {
		if got := EstimateTokens(c.in); got != c.want {
			t.Errorf("EstimateTokens(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestExtractOpenAIUsage(t *testing.T) {
	body := `{"id":"x","usage":{"prompt_tokens":42,"completion_tokens":7,"total_tokens":49}}`
	u := ExtractOpenAIUsage(body)
	if u == nil {
		t.Fatal("expected usage, got nil")
	}
	if u.PromptTokens != 42 || u.CompletionTokens != 7 || u.TotalTokens != 49 {
		t.Errorf("got %+v", u)
	}
}

func TestExtractOpenAIUsage_CachedDetail(t *testing.T) {
	body := `{"id":"x","usage":{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":60}}}`
	u := ExtractOpenAIUsage(body)
	if u == nil {
		t.Fatal("expected usage, got nil")
	}
	if u.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100 (includes cached)", u.PromptTokens)
	}
	if u.CachedTokens != 60 {
		t.Errorf("CachedTokens = %d, want 60", u.CachedTokens)
	}
}

func TestExtractOpenAIUsage_Missing(t *testing.T) {
	if u := ExtractOpenAIUsage(`{"id":"x"}`); u != nil {
		t.Errorf("expected nil, got %+v", u)
	}
	if u := ExtractOpenAIUsage(""); u != nil {
		t.Errorf("expected nil for empty, got %+v", u)
	}
}

// The normalization contract: Anthropic input_tokens EXCLUDES cache fields,
// so PromptTokens must be input + cache_read + cache_creation to give every
// provider the same hit-ratio denominator semantics.
func TestExtractAnthropicUsage(t *testing.T) {
	body := `{"id":"x","usage":{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":40}}`
	u := ExtractAnthropicUsage(body)
	if u == nil {
		t.Fatal("expected usage, got nil")
	}
	if u.PromptTokens != 140 {
		t.Errorf("PromptTokens = %d, want 140 (input+cache_read)", u.PromptTokens)
	}
	if u.CachedTokens != 40 {
		t.Errorf("CachedTokens = %d, want 40", u.CachedTokens)
	}
	if u.CompletionTokens != 25 {
		t.Errorf("CompletionTokens = %d, want 25", u.CompletionTokens)
	}
	if u.TotalTokens != 165 {
		t.Errorf("TotalTokens = %d, want 165", u.TotalTokens)
	}
}

func TestExtractAnthropicUsage_CacheCreationForms(t *testing.T) {
	// Bare-int classic form.
	u := ExtractAnthropicUsage(`{"usage":{"input_tokens":10,"output_tokens":1,"cache_creation_input_tokens":5}}`)
	if u == nil || u.CacheWriteTokens != 5 || u.PromptTokens != 15 {
		t.Errorf("bare cache_creation: %+v", u)
	}
	// TTL-object form: fields summed.
	u = ExtractAnthropicUsage(`{"usage":{"input_tokens":10,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":5,"ephemeral_1h_input_tokens":7}}}`)
	if u == nil || u.CacheWriteTokens != 12 || u.PromptTokens != 22 {
		t.Errorf("TTL-object cache_creation: %+v", u)
	}
}

func TestExtractGeminiUsage(t *testing.T) {
	body := `{"candidates":[],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":8,"cachedContentTokenCount":3}}`
	u := ExtractGeminiUsage(body)
	if u == nil {
		t.Fatal("expected usage, got nil")
	}
	if u.PromptTokens != 12 || u.CompletionTokens != 8 || u.CachedTokens != 3 {
		t.Errorf("got %+v", u)
	}
}

func TestExtractOpenAIStreamUsage(t *testing.T) {
	raw := "data: {\"choices\":[]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":55,\"completion_tokens\":5,\"prompt_tokens_details\":{\"cached_tokens\":30}}}\n\ndata: [DONE]\n\n"
	u := ExtractOpenAIStreamUsage(raw)
	if u == nil {
		t.Fatal("expected usage from stream, got nil")
	}
	if u.PromptTokens != 55 || u.CachedTokens != 30 {
		t.Errorf("stream usage = %+v", u)
	}
}

func TestExtractAnthropicStreamUsage(t *testing.T) {
	raw := "data: {\"type\":\"message_start\",\"usage\":{\"input_tokens\":100,\"cache_read_input_tokens\":40}}\n\n" +
		"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":25}}\n\n"
	u := ExtractAnthropicStreamUsage(raw)
	if u == nil {
		t.Fatal("expected usage from stream, got nil")
	}
	if u.PromptTokens != 140 {
		t.Errorf("PromptTokens = %d, want 140", u.PromptTokens)
	}
	if u.CachedTokens != 40 || u.CompletionTokens != 25 {
		t.Errorf("stream usage = %+v", u)
	}
}

func TestExtractGeminiStreamUsage(t *testing.T) {
	raw := "data: {\"candidates\":[],\"usageMetadata\":{\"promptTokenCount\":9,\"candidatesTokenCount\":2}}\n\n" +
		"data: {\"candidates\":[],\"usageMetadata\":{\"promptTokenCount\":9,\"candidatesTokenCount\":4,\"cachedContentTokenCount\":6}}\n\n"
	u := ExtractGeminiStreamUsage(raw)
	if u == nil {
		t.Fatal("expected usage from stream, got nil")
	}
	if u.PromptTokens != 9 || u.CompletionTokens != 4 || u.CachedTokens != 6 {
		t.Errorf("stream usage = %+v", u)
	}
}

func TestMaxMerge(t *testing.T) {
	a := &Usage{PromptTokens: 100, CachedTokens: 40}
	b := &Usage{PromptTokens: 80, CompletionTokens: 25, CachedTokens: 10, CacheWriteTokens: 5}
	m := MaxMerge(a, b)
	if m.PromptTokens != 100 || m.CachedTokens != 40 || m.CompletionTokens != 25 || m.CacheWriteTokens != 5 {
		t.Errorf("MaxMerge = %+v", m)
	}
	if MaxMerge(nil, b) != b || MaxMerge(a, nil) != a {
		t.Error("MaxMerge nil passthrough broken")
	}
}

func TestMergeUsage_PrefersReported(t *testing.T) {
	reported := &Usage{PromptTokens: 50, CompletionTokens: 30, TotalTokens: 80}
	got := MergeUsage(reported, 999, 999)
	if got.PromptTokens != 50 || got.CompletionTokens != 30 {
		t.Errorf("MergeUsage should prefer reported: %+v", got)
	}
}

func TestMergeUsage_FallbackToEstimate(t *testing.T) {
	got := MergeUsage(nil, 100, 50)
	if got.PromptTokens != 100 || got.CompletionTokens != 50 || got.TotalTokens != 150 {
		t.Errorf("MergeUsage fallback wrong: %+v", got)
	}
}

func TestMergeUsage_FillsTotalWhenMissing(t *testing.T) {
	reported := &Usage{PromptTokens: 10, CompletionTokens: 5} // no TotalTokens
	got := MergeUsage(reported, 0, 0)
	if got.TotalTokens != 15 {
		t.Errorf("expected TotalTokens=15, got %d", got.TotalTokens)
	}
	// The caller's snapshot must not be mutated by the fill.
	if reported.TotalTokens != 0 {
		t.Errorf("input Usage mutated: %+v", reported)
	}
}

func TestExtractModel(t *testing.T) {
	if m := ExtractModel(`{"model":"gpt-4o-mini"}`); m != "gpt-4o-mini" {
		t.Errorf("got %q", m)
	}
	if m := ExtractModel(`{"model":""}`); m != "" {
		t.Errorf("expected empty, got %q", m)
	}
	if m := ExtractModel("not json"); m != "" {
		t.Errorf("expected empty for invalid, got %q", m)
	}
	if m := ExtractModel(""); m != "" {
		t.Errorf("expected empty for empty input, got %q", m)
	}
}
