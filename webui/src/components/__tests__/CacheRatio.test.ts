import { describe, it, expect } from "vitest";
import { detectCacheSource } from "@/components/CacheRatio";

// Focused tests for detectCacheSource. The function must label the cached
// token count by inspecting (in order): explicit provider, response body
// shape (Anthropic content[] blocks or usage keys), and provider hints in
// the response. It must never silently drop back to "unknown" when a
// provider hint is given.

const makeBody = (usage: unknown) =>
  JSON.stringify({
    id: "test",
    object: "chat.completion",
    usage,
  });

describe("detectCacheSource", () => {
  it("identifies Anthropic via explicit provider", () => {
    const body = makeBody({ cache_read_input_tokens: 1200 });
    const src = detectCacheSource(body, "anthropic");
    expect(src.kind).toBe("anthropic");
    expect(src.label).toBe("Anthropic prompt cache");
    expect(src.hint).toContain("1,200");
  });

  it("identifies Anthropic via usage key when no provider hint", () => {
    const body = makeBody({ cache_read_input_tokens: 42 });
    const src = detectCacheSource(body);
    expect(src.kind).toBe("anthropic");
  });

  it("identifies OpenAI via explicit provider", () => {
    const body = makeBody({
      prompt_tokens: 100,
      completion_tokens: 50,
      prompt_tokens_details: { cached_tokens: 75 },
    });
    const src = detectCacheSource(body, "openai");
    expect(src.kind).toBe("openai");
    expect(src.label).toBe("OpenAI cached tokens");
    expect(src.hint).toContain("75");
  });

  it("identifies OpenAI-compatible explicitly and labels accordingly", () => {
    const body = makeBody({ prompt_tokens_details: { cached_tokens: 10 } });
    const src = detectCacheSource(body, "openai-compatible");
    expect(src.kind).toBe("openai");
    expect(src.label).toBe("OpenAI-compatible cached tokens");
  });

  it("identifies OpenAI via usage.prompt_tokens_details.cached_tokens", () => {
    const body = makeBody({ prompt_tokens_details: { cached_tokens: 9 } });
    const src = detectCacheSource(body);
    expect(src.kind).toBe("openai");
  });

  it("identifies Gemini via usage_metadata.cachedContentTokenCount", () => {
    const body = JSON.stringify({ usage_metadata: { cachedContentTokenCount: 33 } });
    const src = detectCacheSource(body);
    expect(src.kind).toBe("gemini");
    expect(src.label).toBe("Gemini cached content");
    expect(src.hint).toContain("33");
  });

  it("identifies Gemini via modelVersion containing 'gemini'", () => {
    const body = JSON.stringify({ modelVersion: "gemini-1.5-pro", usage_metadata: {} });
    const src = detectCacheSource(body);
    expect(src.kind).toBe("gemini");
  });

  it("returns unknown for a body with no recognizable cache usage", () => {
    const body = makeBody({ prompt_tokens: 10, completion_tokens: 5 });
    const src = detectCacheSource(body);
    expect(src.kind).toBe("unknown");
  });

  it("returns unknown for an empty or non-JSON body", () => {
    expect(detectCacheSource("").kind).toBe("unknown");
    expect(detectCacheSource("not json at all").kind).toBe("unknown");
  });

  it("prefers explicit provider over usage key when they disagree", () => {
    // Body looks OpenAI-shaped but provider says anthropic — provider wins.
    const body = makeBody({
      prompt_tokens_details: { cached_tokens: 9 },
    });
    const src = detectCacheSource(body, "anthropic");
    expect(src.kind).toBe("anthropic");
  });

  it("formats hint using locale-separated thousands", () => {
    const body = makeBody({ cache_read_input_tokens: 1234567 });
    const src = detectCacheSource(body, "anthropic");
    expect(src.hint).toMatch(/1,234,567/);
  });
});
