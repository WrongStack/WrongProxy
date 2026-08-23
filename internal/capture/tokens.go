// Package capture implements request/response capture for WrongProxy.
//
// Token counting is heuristic (chars/4 + per-message overhead). It is intentionally
// lightweight to avoid a tokenizer dependency. When the upstream reports a real
// `usage` block, those numbers take precedence (see RecordUsage).
//
// Usage normalization contract (all extractors obey it):
//
//	PromptTokens     = ALL input tokens processed (uncached + cache-read + cache-write)
//	CachedTokens     = cache READ hits (served from provider prompt cache)
//	CacheWriteTokens = cache WRITE (Anthropic cache_creation only; 0 elsewhere)
//
// OpenAI and Gemini report prompt_tokens including the cached portion, so their
// extractors keep the reported number. Anthropic reports input_tokens EXCLUDING
// cache_read_input_tokens and cache_creation_input_tokens, so its extractor adds
// them back — every provider therefore yields the same denominator semantics for
// cache hit ratio = CachedTokens / PromptTokens.
package capture

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Usage is the normalized usage block used across providers.
type Usage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	CachedTokens     int64 `json:"cached_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
}

// EstimateTokens returns a fast, dependency-free token estimate.
//
// The rule is: tokens ≈ chars/4 + 4 per message for role markers.
// This is approximate but consistent across providers.
func EstimateTokens(s string) int64 {
	if s == "" {
		return 0
	}
	return int64(len(s)/4 + 1)
}

// ExtractOpenAIUsage tries to parse an OpenAI-style usage block, including the
// prompt_tokens_details.cached_tokens detail that carries cache-hit tokens.
func ExtractOpenAIUsage(raw string) *Usage {
	if raw == "" {
		return nil
	}
	var env struct {
		Usage *struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
			PromptTokensDetails *struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil || env.Usage == nil {
		return nil
	}
	u := env.Usage
	if u.PromptTokens == 0 && u.CompletionTokens == 0 {
		return nil
	}
	cached := int64(0)
	if u.PromptTokensDetails != nil {
		cached = u.PromptTokensDetails.CachedTokens
	}
	return &Usage{
		PromptTokens:     u.PromptTokens, // already includes cached per OpenAI semantics
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		CachedTokens:     cached,
	}
}

// ExtractAnthropicUsage tries to parse an Anthropic-style usage block.
// cache_creation may be either a bare count (classic) or an object keyed by
// TTL ({"ephemeral_5m_input_tokens": N, ...}) — both are summed into
// CacheWriteTokens. PromptTokens is normalized to input + cache_read +
// cache_creation so downstream ratio math has an honest denominator.
func ExtractAnthropicUsage(raw string) *Usage {
	if raw == "" {
		return nil
	}
	var env struct {
		Usage *struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
			CacheRead    int64 `json:"cache_read_input_tokens"`
			// CacheCreation accepts the bare-int form; the object form is
			// decoded separately below.
			CacheCreation     int64           `json:"cache_creation_input_tokens"`
			CacheCreationSpec json.RawMessage `json:"cache_creation"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil || env.Usage == nil {
		return nil
	}
	u := env.Usage
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheRead == 0 {
		return nil
	}
	write := u.CacheCreation
	if len(u.CacheCreationSpec) > 0 && string(u.CacheCreationSpec) != "null" {
		var byTTL map[string]int64
		if err := json.Unmarshal(u.CacheCreationSpec, &byTTL); err == nil {
			for _, v := range byTTL {
				write += v
			}
		}
	}
	prompt := u.InputTokens + u.CacheRead + write
	return &Usage{
		PromptTokens:     prompt,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      prompt + u.OutputTokens,
		CachedTokens:     u.CacheRead,
		CacheWriteTokens: write,
	}
}

// ExtractGeminiUsage tries to parse a Gemini usageMetadata block. Gemini's
// promptTokenCount already includes cachedContentTokenCount, matching the
// normalization contract.
func ExtractGeminiUsage(raw string) *Usage {
	if raw == "" {
		return nil
	}
	var env struct {
		UsageMetadata *struct {
			PromptTokenCount     int64 `json:"promptTokenCount"`
			CandidatesTokenCount int64 `json:"candidatesTokenCount"`
			CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil || env.UsageMetadata == nil {
		return nil
	}
	um := env.UsageMetadata
	if um.PromptTokenCount == 0 && um.CandidatesTokenCount == 0 {
		return nil
	}
	return &Usage{
		PromptTokens:     um.PromptTokenCount,
		CompletionTokens: um.CandidatesTokenCount,
		TotalTokens:      um.PromptTokenCount + um.CandidatesTokenCount,
		CachedTokens:     um.CachedContentTokenCount,
	}
}

// sseDataLine matches one SSE `data:` line and captures its payload.
var sseDataLine = regexp.MustCompile(`(?m)^data:\s?(.*)$`)

// ssePayloads returns the payloads of every data: frame in an SSE capture.
func ssePayloads(raw string) []string {
	if raw == "" || !strings.Contains(raw, "data:") {
		return nil
	}
	m := sseDataLine.FindAllStringSubmatch(raw, -1)
	out := make([]string, 0, len(m))
	for _, mm := range m {
		p := strings.TrimSpace(mm[1])
		if p == "" || p == "[DONE]" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// ExtractOpenAIStreamUsage scans SSE frames for chat.completion.chunk usage
// blocks. OpenAI emits one final chunk carrying usage (when
// stream_options.include_usage is set); the last frame with a usage object
// wins. The SSE capture may be a truncated ring buffer (middle frames dropped)
// but usage always arrives near the end, so this is reliable.
func ExtractOpenAIStreamUsage(raw string) *Usage {
	var last *Usage
	for _, p := range ssePayloads(raw) {
		if u := ExtractOpenAIUsage(p); u != nil {
			last = u
		}
	}
	return last
}

// ExtractAnthropicStreamUsage merges usage across Anthropic SSE events:
// message_start carries input_tokens + cache fields, message_delta carries the
// final output_tokens. Either may be missing if the capture is truncated, so
// both are merged field-wise.
func ExtractAnthropicStreamUsage(raw string) *Usage {
	var in, cacheRead, write, out int64
	seen := false
	for _, p := range ssePayloads(raw) {
		var env struct {
			Type  string `json:"type"`
			Usage *struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
				CacheRead    int64 `json:"cache_read_input_tokens"`
				// Bare-int classic field plus the TTL-object form.
				CacheCreation     int64           `json:"cache_creation_input_tokens"`
				CacheCreationSpec json.RawMessage `json:"cache_creation"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(p), &env); err != nil || env.Usage == nil {
			continue
		}
		u := env.Usage
		seen = true
		if u.InputTokens > 0 {
			in = u.InputTokens
		}
		if u.CacheRead > 0 {
			cacheRead = u.CacheRead
		}
		w := u.CacheCreation
		if len(u.CacheCreationSpec) > 0 && string(u.CacheCreationSpec) != "null" {
			var byTTL map[string]int64
			if err := json.Unmarshal(u.CacheCreationSpec, &byTTL); err == nil {
				for _, v := range byTTL {
					w += v
				}
			}
		}
		if w > 0 {
			write = w
		}
		if u.OutputTokens > 0 {
			out = u.OutputTokens
		}
	}
	if !seen {
		return nil
	}
	prompt := in + cacheRead + write
	return &Usage{
		PromptTokens:     prompt,
		CompletionTokens: out,
		TotalTokens:      prompt + out,
		CachedTokens:     cacheRead,
		CacheWriteTokens: write,
	}
}

// ExtractGeminiStreamUsage scans Gemini SSE chunks; each carries cumulative
// usageMetadata, so the last frame wins.
func ExtractGeminiStreamUsage(raw string) *Usage {
	var last *Usage
	for _, p := range ssePayloads(raw) {
		if u := ExtractGeminiUsage(p); u != nil {
			last = u
		}
	}
	return last
}

// ExtractAnyStreamUsage scans SSE frames with every provider extractor and
// merges the snapshots field-wise. Wire shape does not always follow the
// route: Anthropic-compatible relays (MiniMax) are reached through
// OpenAI-compatible routing, and aggregators mix shapes. Extractors keyed on
// provider-specific fields (prompt_tokens vs input_tokens vs usageMetadata)
// return nil on foreign frames, so cross-shape false positives can't occur.
func ExtractAnyStreamUsage(raw string) *Usage {
	return MaxMerge(
		ExtractOpenAIStreamUsage(raw),
		MaxMerge(
			ExtractAnthropicStreamUsage(raw),
			ExtractGeminiStreamUsage(raw),
		),
	)
}

// ExtractBestUsage tries the plain-body extractors (non-stream JSON) and the
// SSE scanners (streaming) against a captured response and returns the best
// merged snapshot. Used at capture time and by the catalog backfill for rows
// written before a provider's wire shape was understood.
func ExtractBestUsage(raw string) *Usage {
	return MaxMerge(
		MaxMerge(
			ExtractOpenAIUsage(raw),
			MaxMerge(ExtractAnthropicUsage(raw), ExtractGeminiUsage(raw)),
		),
		ExtractAnyStreamUsage(raw),
	)
}

// MaxMerge merges candidate usage snapshots field-wise, keeping the maximum of
// each field. Streaming captures can evict early frames (ring buffer), so a
// later partial extraction must not erase earlier knowledge: input tokens come
// from the stream head (Anthropic message_start), output from the tail.
func MaxMerge(a, b *Usage) *Usage {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return &Usage{
		PromptTokens:     max64(a.PromptTokens, b.PromptTokens),
		CompletionTokens: max64(a.CompletionTokens, b.CompletionTokens),
		TotalTokens:      max64(a.TotalTokens, b.TotalTokens),
		CachedTokens:     max64(a.CachedTokens, b.CachedTokens),
		CacheWriteTokens: max64(a.CacheWriteTokens, b.CacheWriteTokens),
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// MergeUsage prefers upstream-reported numbers, falls back to the local
// estimate. It never mutates the caller's Usage; a normalized copy is
// returned when TotalTokens needs backfilling.
func MergeUsage(reported *Usage, promptEst, completionEst int64) *Usage {
	if reported == nil {
		return &Usage{
			PromptTokens:     promptEst,
			CompletionTokens: completionEst,
			TotalTokens:      promptEst + completionEst,
		}
	}
	if reported.TotalTokens == 0 {
		cp := *reported
		cp.TotalTokens = cp.PromptTokens + cp.CompletionTokens
		return &cp
	}
	return reported
}

// ExtractModel pulls the model name from a typical chat completions request body.
func ExtractModel(body string) string {
	if body == "" {
		return ""
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal([]byte(body), &req); err == nil {
		return strings.TrimSpace(req.Model)
	}
	return ""
}
