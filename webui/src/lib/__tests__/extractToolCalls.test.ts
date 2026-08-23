import { describe, it, expect } from "vitest";
import { extractToolCalls } from "@/pages/RequestDetail";

// Focused tests for extractToolCalls. The function covers three paths in
// order: (1) OpenAI non-stream response with results in the request body,
// (2) Anthropic non-stream response with results in the request body,
// (3) Streaming/SSE fallback that dedupes by id/name+args.

const JSON_RE = (s: unknown) => JSON.stringify(s);

describe("extractToolCalls — OpenAI non-stream", () => {
  it("pairs an assistant tool_call with a role:tool result from the request body", () => {
    const requestBody = JSON_RE({
      model: "gpt-4o",
      messages: [
        { role: "user", content: "what's the weather in Paris?" },
        { role: "assistant", tool_calls: [{ id: "call_1", function: { name: "get_weather" } }] },
        { role: "tool", tool_call_id: "call_1", content: JSON_RE({ temp_c: 18 }) },
      ],
    });
    const responseBody = JSON_RE({
      choices: [
        {
          message: {
            tool_calls: [
              {
                id: "call_1",
                function: {
                  name: "get_weather",
                  arguments: JSON_RE({ city: "Paris" }),
                },
              },
            ],
          },
        },
      ],
    });

    const calls = extractToolCalls(requestBody, responseBody);
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({
      index: 0,
      id: "call_1",
      name: "get_weather",
      args: { city: "Paris" },
      status: "resulted",
      provider: "openai",
    });
    // Result was the string body from role:tool — tryParse JSON-parses
    // it on the way in, so the stored value is the parsed object, not
    // the original string. (The renderer, JsonView, accepts either.)
    expect(calls[0].result).toEqual({ temp_c: 18 });
  });

  it("marks a call as 'called' when no matching tool result is in the request body", () => {
    const responseBody = JSON_RE({
      choices: [
        {
          message: {
            tool_calls: [
              { id: "call_2", function: { name: "lookup_user", arguments: "{}" } },
            ],
          },
        },
      ],
    });

    const calls = extractToolCalls("{}", responseBody);
    expect(calls).toHaveLength(1);
    expect(calls[0].status).toBe("called");
    expect(calls[0].result).toBeUndefined();
  });

  it("handles malformed arguments by passing the raw string through", () => {
    const responseBody = JSON_RE({
      choices: [
        {
          message: {
            tool_calls: [
              { id: "call_3", function: { name: "broken", arguments: "{not json" } },
            ],
          },
        },
      ],
    });

    const calls = extractToolCalls("{}", responseBody);
    expect(calls[0].args).toBe("{not json");
  });
});

describe("extractToolCalls — Anthropic non-stream", () => {
  it("pairs a tool_use block with its tool_result by id", () => {
    const requestBody = JSON_RE({
      model: "claude-3-5-sonnet",
      messages: [
        { role: "user", content: "summarize this" },
        {
          role: "assistant",
          content: [{ type: "text", text: "fetching" }, { type: "tool_use", id: "tu_1", name: "fetch_url", input: { url: "https://x.test" } }],
        },
        {
          role: "user",
          content: [{ type: "tool_result", tool_use_id: "tu_1", content: "body content" }],
        },
      ],
    });
    const responseBody = JSON_RE({
      content: [{ type: "tool_use", id: "tu_1", name: "fetch_url", input: { url: "https://x.test" } }],
    });

    const calls = extractToolCalls(requestBody, responseBody);
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({
      id: "tu_1",
      name: "fetch_url",
      args: { url: "https://x.test" },
      status: "resulted",
      provider: "anthropic",
    });
    expect(calls[0].result).toBe("body content");
  });

  it("flattens Anthropic tool_result content arrays to text", () => {
    const requestBody = JSON_RE({
      messages: [
        {
          role: "user",
          content: [
            {
              type: "tool_result",
              tool_use_id: "tu_2",
              content: [
                { type: "text", text: "line one" },
                { type: "text", text: "line two" },
              ],
            },
          ],
        },
      ],
    });
    const responseBody = JSON_RE({
      content: [{ type: "tool_use", id: "tu_2", name: "read", input: {} }],
    });

    const calls = extractToolCalls(requestBody, responseBody);
    expect(calls[0].result).toBe("line one\nline two");
  });

  it("renders a tool_use_error block as [tool_use_error] <msg>", () => {
    const requestBody = JSON_RE({
      messages: [
        {
          role: "user",
          content: [
            {
              type: "tool_result",
              tool_use_id: "tu_3",
              content: [{ type: "tool_use_error", error: "permission denied" }],
            },
          ],
        },
      ],
    });
    const responseBody = JSON_RE({
      content: [{ type: "tool_use", id: "tu_3", name: "write", input: {} }],
    });

    const calls = extractToolCalls(requestBody, responseBody);
    expect(calls[0].result).toBe("[tool_use_error] permission denied");
  });
});

describe("extractToolCalls — Streaming / SSE fallback", () => {
  it("dedupes a single OpenAI tool_call spread across many SSE delta frames", () => {
    const sse = [
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_s","function":{"name":"search","arguments":"{\\"q\\":\\"x\\""}}]}}]}`,
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\\" extra\\""}}]}}]}`,
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]}}]}`,
      `data: [DONE]`,
    ].join("\n");

    const calls = extractToolCalls("", sse);
    // All three frames describe the SAME tool call (same id+name) and
    // must collapse into one entry. The args fingerprint is order-stable
    // so the merge is deterministic.
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({
      id: "call_s",
      name: "search",
      provider: "openai",
      status: "called",
    });
  });

  it("dedupes Anthropic tool_use blocks across SSE frames by name+args", () => {
    const sse = [
      `data: {"content":[{"type":"tool_use","id":"u_1","name":"lookup","input":{"id":42}}]}`,
      `data: {"content":[{"type":"tool_use","id":"u_1","name":"lookup","input":{"id":42}}]}`, // duplicate frame
    ].join("\n");

    const calls = extractToolCalls("", sse);
    expect(calls).toHaveLength(1);
    expect(calls[0].name).toBe("lookup");
  });

  it("keeps distinct tool calls even when SSE frames reorder object keys", () => {
    // Same call but with key order swapped between frames. The dedupe
    // fingerprint uses stableStringify, so the two frames still collapse.
    const sse = [
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_o","function":{"name":"f","arguments":"{\\"a\\":1,\\"b\\":2}"}}]}}]}`,
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\\"b\\":2,\\"a\\":1}"}}]}}]}`,
    ].join("\n");

    const calls = extractToolCalls("", sse);
    expect(calls).toHaveLength(1);
  });

  it("tolerates a malformed SSE frame without losing the others", () => {
    const sse = [
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"ok","function":{"name":"a","arguments":"{}"}}]}}]}`,
      `data: { this is not json`, // malformed
      `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"ok","function":{"name":"a","arguments":"{}"}}]}}]}`, // duplicate of first
    ].join("\n");

    const calls = extractToolCalls("", sse);
    // The malformed frame is dropped, the duplicate is deduped — one
    // surviving tool call from the surviving valid frame.
    expect(calls).toHaveLength(1);
    expect(calls[0].name).toBe("a");
  });
});

describe("extractToolCalls — Edge cases", () => {
  it("returns an empty list when both bodies are empty", () => {
    expect(extractToolCalls("", "")).toEqual([]);
  });

  it("returns an empty list when bodies are not JSON and not SSE", () => {
    expect(extractToolCalls("not json", "also not json")).toEqual([]);
  });

  it("ignores non-tool content blocks in an Anthropic response", () => {
    const responseBody = JSON_RE({
      content: [{ type: "text", text: "no tools used here" }],
    });
    expect(extractToolCalls("{}", responseBody)).toEqual([]);
  });
});
