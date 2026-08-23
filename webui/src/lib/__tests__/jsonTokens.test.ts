import { describe, it, expect } from "vitest";
import { tokenizeJson } from "@/lib/jsonTokens";

// Focused tests for the tokenizer used by JsonView. The tokenizer must
// classify every character into one of six kinds: punc | key | string |
// number | bool | null. Whitespace is skipped (it is rendered by <pre>
// CSS), not tokenized.

describe("tokenizeJson", () => {
  it("classifies primitives", () => {
    expect(tokenizeJson("true")).toEqual([{ kind: "bool", value: "true" }]);
    expect(tokenizeJson("false")).toEqual([{ kind: "bool", value: "false" }]);
    expect(tokenizeJson("null")).toEqual([{ kind: "null", value: "null" }]);
    expect(tokenizeJson("42")).toEqual([{ kind: "number", value: "42" }]);
    expect(tokenizeJson("-3.14")).toEqual([{ kind: "number", value: "-3.14" }]);
    expect(tokenizeJson("1e9")).toEqual([{ kind: "number", value: "1e9" }]);
    expect(tokenizeJson("1.5E-3")).toEqual([{ kind: "number", value: "1.5E-3" }]);
  });

  it("classifies strings (with escapes preserved)", () => {
    const tokens = tokenizeJson('"hello\\nworld"');
    expect(tokens).toEqual([
      // The tokenizer preserves the raw escape so the renderer can
      // pretty-print verbatim. The string is treated as a single token.
      { kind: "string", value: '"hello\\nworld"' },
    ]);
  });

  it("detects object keys (string before colon is a key)", () => {
    const tokens = tokenizeJson('{"name":"ada","age":36}');
    expect(tokens).toEqual([
      { kind: "punc", value: "{" },
      { kind: "key", value: '"name"' },
      { kind: "punc", value: ":" },
      { kind: "string", value: '"ada"' },
      { kind: "punc", value: "," },
      { kind: "key", value: '"age"' },
      { kind: "punc", value: ":" },
      { kind: "number", value: "36" },
      { kind: "punc", value: "}" },
    ]);
  });

  it("treats a string inside an array as a value, not a key", () => {
    const tokens = tokenizeJson('["a","b"]');
    // After '[' there's no colon lookahead, so "a" is a string value, not a key.
    expect(tokens).toEqual([
      { kind: "punc", value: "[" },
      { kind: "string", value: '"a"' },
      { kind: "punc", value: "," },
      { kind: "string", value: '"b"' },
      { kind: "punc", value: "]" },
    ]);
  });

  it("handles whitespace without emitting tokens for it", () => {
    const tokens = tokenizeJson('  {  "k" :  1  } ');
    // Whitespace must not produce any token — the <pre> handles layout.
    expect(tokens.every((t) => t.value.trim().length > 0)).toBe(true);
    expect(tokens.find((t) => t.kind === "key")).toEqual({ kind: "key", value: '"k"' });
  });

  it("does not lose data on malformed input — emits fallback char tokens", () => {
    // An unterminated string: tokenizer falls back to a `string` token for
    // the raw char and continues. The result should never be empty for a
    // non-empty input.
    const tokens = tokenizeJson('{"k":');
    expect(tokens.length).toBeGreaterThan(0);
    expect(tokens.find((t) => t.kind === "key")).toEqual({ kind: "key", value: '"k"' });
  });

  it("returns an empty array for an empty input", () => {
    expect(tokenizeJson("")).toEqual([]);
  });

  it("captures nested object keys at any depth", () => {
    const tokens = tokenizeJson('{"a":{"b":1}}');
    const keys = tokens.filter((t) => t.kind === "key").map((t) => t.value);
    expect(keys).toEqual(['"a"', '"b"']);
  });

  it("does not misclassify a colon-bearing key as a value", () => {
    // The string "url" appears before a colon at any depth — must be a key.
    const tokens = tokenizeJson('{"url":"https://x.test/path"}');
    const firstKey = tokens.find((t) => t.kind === "key");
    const firstString = tokens.find((t) => t.kind === "string");
    expect(firstKey?.value).toBe('"url"');
    expect(firstString?.value).toBe('"https://x.test/path"');
  });
});
