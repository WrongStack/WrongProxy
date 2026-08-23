import { describe, it, expect } from "vitest";
import {
  parseRequestBody,
  parseResponseBody,
  shapeFromPath,
  type ParsedRequest,
} from "@/lib/requestView";

const J = (v: unknown) => JSON.stringify(v);

describe("shapeFromPath — wire shape from URL path", () => {
  it("recognizes Anthropic-shaped relays behind generic routing", () => {
    // The exact case from live traffic: minimax exposes an Anthropic-shaped
    // endpoint, but the routing provider label says "openai-compatible".
    expect(shapeFromPath("/proxy/api.minimax.io/anthropic/v1/messages")).toBe("anthropic");
  });
  it("recognizes the canonical Anthropic path", () => {
    expect(shapeFromPath("/proxy/api.anthropic.com/v1/messages")).toBe("anthropic");
  });
  it("recognizes OpenAI chat completions", () => {
    expect(shapeFromPath("/proxy/api.openai.com/v1/chat/completions")).toBe("openai");
    expect(shapeFromPath("/proxy/api.z.ai/api/coding/paas/v4/chat/completions")).toBe("openai");
  });
  it("returns unknown for paths without a shape signal", () => {
    expect(shapeFromPath("/proxy/relay.example.com/v1/")).toBe("unknown");
  });
});

describe("parseRequestBody — Anthropic relay behind openai-compatible routing", () => {
  // Regression: live minimax request (api.minimax.io/anthropic/v1/messages)
  // whose body carries only text blocks — no tools, no thinking, no system
  // array. Body heuristics alone misread it as OpenAI (content array joined
  // as a single text); the path hint must force the Anthropic shape.
  it("uses the path hint to pick the Anthropic shape when the body is ambiguous", () => {
    const body = J({
      model: "MiniMax-M3",
      max_tokens: 128000,
      messages: [
        { role: "user", content: [{ type: "text", text: "Review the following diff" }] },
      ],
    });

    // Without a hint this specific body is ambiguous — documented behavior.
    const noHint = parseRequestBody(body);
    // With the real URL the shape is Anthropic and the text block is
    // extracted as content, not JSON-joined into one string.
    const p = parseRequestBody(body, "/proxy/api.minimax.io/anthropic/v1/messages");
    expect(p.shape).toBe("anthropic");
    expect(p.model).toBe("MiniMax-M3");
    expect(p.messages).toHaveLength(1);
    expect(p.messages[0]).toMatchObject({ role: "user", text: "Review the following diff" });
    expect(p.params.map((x) => x.key)).toContain("max_tokens");
    // sanity: the hint did not come from a body heuristic on this body
    expect(noHint.shape).not.toBe("anthropic");
  });

  it("still parses a real Anthropic body (tools + system array) without a hint", () => {
    const body = J({
      model: "claude-sonnet-4-5",
      system: [{ type: "text", text: "be brief" }],
      messages: [
        { role: "user", content: [{ type: "text", text: "hello" }] },
      ],
      tools: [
        { name: "get_weather", description: "Get weather", input_schema: { type: "object" } },
      ],
    });
    const p = parseRequestBody(body);
    expect(p.shape).toBe("anthropic");
    expect(p.system).toEqual(["be brief"]);
    expect(p.tools[0]?.name).toBe("get_weather");
  });
});

describe("parseRequestBody — OpenAI", () => {
  it("normalizes messages, tool defs, params and stream flag", () => {
    const body = J({
      model: "gpt-4o",
      stream: true,
      temperature: 0.7,
      max_completion_tokens: 1024,
      messages: [
        { role: "system", content: "be brief" },
        { role: "user", content: "hello" },
        {
          role: "assistant",
          content: null,
          tool_calls: [
            { id: "call_1", type: "function", function: { name: "get_weather", arguments: J({ city: "Paris" }) } },
          ],
        },
        { role: "tool", tool_call_id: "call_1", content: J({ temp_c: 18 }) },
      ],
      tools: [
        {
          type: "function",
          function: {
            name: "get_weather",
            description: "Get weather",
            parameters: { type: "object", properties: { city: { type: "string" } } },
          },
        },
      ],
    });

    const p = parseRequestBody(body);
    expect(p.shape).toBe("openai");
    expect(p.model).toBe("gpt-4o");
    expect(p.stream).toBe(true);
    // System-role messages are hoisted out of the conversation timeline.
    expect(p.system).toEqual(["be brief"]);
    expect(p.messages).toHaveLength(3);
    expect(p.messages[0]).toMatchObject({ role: "user", text: "hello" });
    expect(p.messages[1].toolCalls?.[0]).toMatchObject({
      id: "call_1",
      name: "get_weather",
      status: "called",
      provider: "openai",
    });
    expect(p.messages[2]).toMatchObject({ role: "tool", toolCallId: "call_1" });
    expect(p.tools).toHaveLength(1);
    expect(p.tools[0].name).toBe("get_weather");
    // params exclude the structural keys
    expect(p.params.map((x) => x.key)).toEqual(["temperature", "max_completion_tokens"]);
  });

  it("treats string system as a system entry for openai too", () => {
    const p = parseRequestBody(J({ model: "gpt-4o", messages: [{ role: "user", content: "hi" }], system: "sys" }));
    expect(p.system).toEqual(["sys"]);
    expect(p.messages[0].text).toBe("hi");
  });
});

describe("parseRequestBody — Anthropic", () => {
  it("parses system array, tool defs with input_schema, tool_result blocks", () => {
    const body = J({
      model: "claude-sonnet-4-5",
      max_tokens: 1024,
      stream: false,
      system: [{ type: "text", text: "be terse" }],
      messages: [
        { role: "user", content: [{ type: "text", text: "what time is it?" }] },
        {
          role: "assistant",
          content: [
            { type: "text", text: "let me check" },
            { type: "tool_use", id: "tu_1", name: "now", input: { tz: "UTC" } },
          ],
        },
        {
          role: "user",
          content: [{ type: "tool_result", tool_use_id: "tu_1", content: "12:00" }],
        },
      ],
      tools: [{ name: "now", description: "clock", input_schema: { type: "object" } }],
    });

    const p = parseRequestBody(body);
    expect(p.shape).toBe("anthropic");
    expect(p.system).toEqual(["be terse"]);
    expect(p.messages).toHaveLength(3);
    // assistant tool_use surfaced as toolCalls
    expect(p.messages[1].toolCalls?.[0]).toMatchObject({ id: "tu_1", name: "now", provider: "anthropic" });
    // tool_result collapsed to role:"tool"
    expect(p.messages[2]).toMatchObject({ role: "tool", toolCallId: "tu_1", text: "12:00" });
    expect(p.tools[0]).toMatchObject({ name: "now", parameters: { type: "object" } });
    expect(p.params.map((x) => x.key)).toEqual(["max_tokens"]);
  });
});

describe("parseRequestBody — Gemini", () => {
  it("parses contents/parts, function declarations and systemInstruction", () => {
    const body = J({
      model: "gemini-2.5-pro",
      systemInstruction: { parts: [{ text: "be nice" }] },
      contents: [
        { role: "user", parts: [{ text: "hi" }] },
        {
          role: "model",
          parts: [{ functionCall: { name: "now", args: { tz: "UTC" } } }],
        },
      ],
      tools: [{ functionDeclarations: [{ name: "now", description: "clock" }] }],
      generationConfig: { temperature: 0.2 },
    });

    const p = parseRequestBody(body);
    expect(p.shape).toBe("gemini");
    expect(p.system).toEqual(["be nice"]);
    expect(p.messages[0]).toMatchObject({ role: "user", text: "hi" });
    expect(p.messages[1].toolCalls?.[0]).toMatchObject({ name: "now", args: { tz: "UTC" } });
    expect(p.tools[0]).toMatchObject({ name: "now" });
    expect(p.params.map((x) => x.key)).toEqual(["model", "generationConfig"]);
  });
});

describe("parseResponseBody", () => {
  it("openai non-stream: text + tool call paired with request tool result", () => {
    const req = J({
      model: "gpt-4o",
      messages: [
        { role: "user", content: "weather?" },
        { role: "assistant", tool_calls: [{ id: "call_1", function: { name: "get_weather" } }] },
        { role: "tool", tool_call_id: "call_1", content: J({ temp_c: 18 }) },
      ],
    });
    const resp = J({
      model: "gpt-4o",
      choices: [
        {
          finish_reason: "tool_calls",
          message: {
            content: null,
            tool_calls: [
              { id: "call_1", type: "function", function: { name: "get_weather", arguments: J({ city: "Paris" }) } },
            ],
          },
        },
      ],
      usage: { prompt_tokens: 100, completion_tokens: 10, prompt_tokens_details: { cached_tokens: 60 } },
    });

    const p = parseResponseBody(resp, req);
    expect(p.shape).toBe("openai");
    expect(p.text).toBe("");
    expect(p.toolCalls).toHaveLength(1);
    expect(p.toolCalls[0]).toMatchObject({ name: "get_weather", status: "resulted" });
    expect(p.toolCalls[0].args).toEqual({ city: "Paris" });
    expect(p.usage).toEqual({ prompt: 100, completion: 10, cached: 60 });
    expect(p.finishReason).toBe("tool_calls");
  });

  it("openai stream: merges content deltas, tool-call fragments and final usage", () => {
    // Fixtures are built via JSON.stringify to avoid hand-escaped brace bugs.
    const sse = [
      `data: ${J({ choices: [{ delta: { content: "Hel" } }] })}`,
      `data: ${J({ choices: [{ delta: { content: "lo" } }] })}`,
      `data: ${J({ choices: [{ delta: { tool_calls: [{ id: "call_9", function: { name: "now", arguments: '{"tz":' } }] } }] })}`,
      `data: ${J({ choices: [{ delta: { tool_calls: [{ function: { arguments: '"UTC"}' } }] } }] })}`,
      `data: ${J({ choices: [{ delta: {}, finish_reason: "tool_calls" }] })}`,
      `data: ${J({ choices: [], usage: { prompt_tokens: 42, completion_tokens: 7, prompt_tokens_details: { cached_tokens: 20 } } })}`,
      "data: [DONE]",
      "",
    ].join("\n\n");
    const p = parseResponseBody(sse);
    expect(p.shape).toBe("openai");
    expect(p.text).toBe("Hello");
    expect(p.toolCalls).toHaveLength(1);
    expect((p.toolCalls[0].args as any).tz).toBe("UTC");
    expect(p.usage).toEqual({ prompt: 42, completion: 7, cached: 20 });
  });

  it("anthropic non-stream: text + thinking + tool_use, usage incl. cache fields", () => {
    const req = J({
      model: "claude-sonnet-4-5",
      messages: [
        { role: "user", content: "t" },
        {
          role: "user",
          content: [{ type: "tool_result", tool_use_id: "tu_2", content: "ok" }],
        },
      ],
    });
    const resp = J({
      model: "claude-sonnet-4-5",
      content: [
        { type: "thinking", thinking: "pondering" },
        { type: "text", text: "answer" },
        { type: "tool_use", id: "tu_2", name: "now", input: { tz: "UTC" } },
      ],
      usage: {
        input_tokens: 100,
        output_tokens: 25,
        cache_read_input_tokens: 40,
        cache_creation_input_tokens: 5,
      },
    });
    const p = parseResponseBody(resp, req);
    expect(p.shape).toBe("anthropic");
    expect(p.text).toBe("answer");
    expect(p.reasoning).toBe("pondering");
    expect(p.toolCalls[0]).toMatchObject({ id: "tu_2", name: "now", status: "resulted" });
    expect(p.usage).toEqual({ prompt: 145, completion: 25, cached: 40, cacheWrite: 5 });
  });

  it("anthropic stream: message_start + deltas + message_delta merge", () => {
    const sse = [
      'data: {"type":"message_start","message":{"model":"claude-sonnet-4-5","usage":{"input_tokens":100,"cache_read_input_tokens":40}}}',
      'data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}',
      'data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hmm"}}',
      'data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\\"tz\\":"}}',
      'data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"\\"UTC\\"}"}}',
      'data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":25}}',
      "",
    ].join("\n\n");
    const p = parseResponseBody(sse);
    expect(p.shape).toBe("anthropic");
    expect(p.text).toBe("hi");
    expect(p.reasoning).toBe("hmm");
    // input_json_delta without a preceding tool_use block is dropped
    expect(p.toolCalls).toHaveLength(0);
    expect(p.usage).toEqual({ prompt: 140, completion: 25, cached: 40 });
  });

  it("gemini: candidates parts + usageMetadata", () => {
    const resp = J({
      modelVersion: "gemini-2.5-pro",
      candidates: [
        {
          finishReason: "STOP",
          content: { parts: [{ text: "hello" }, { text: " world" }] },
        },
      ],
      usageMetadata: { promptTokenCount: 10, candidatesTokenCount: 5, cachedContentTokenCount: 2 },
    });
    const p = parseResponseBody(resp);
    expect(p.shape).toBe("gemini");
    expect(p.text).toBe("hello world");
    expect(p.usage).toEqual({ prompt: 10, completion: 5, cached: 2 });
    expect(p.finishReason).toBe("STOP");
  });

  it("returns unknown shape for non-JSON bodies without throwing", () => {
    const p = parseResponseBody("upstream unavailable");
    expect(p.shape).toBe("unknown");
    expect(p.text).toBe("");
    expect(p.toolCalls).toEqual([]);
    const q = parseRequestBody("");
    expect(q.shape).toBe("unknown");
  });
});

describe("parseRequestBody — edge shapes", () => {
  it("handles image parts in openai multimodal content", () => {
    const body = J({
      model: "gpt-4o",
      messages: [
        {
          role: "user",
          content: [
            { type: "text", text: "what is this?" },
            { type: "image_url", image_url: { url: "data:image/png;base64,..." } },
          ],
        },
      ],
    });
    const p = parseRequestBody(body);
    expect(p.messages[0].text).toBe("what is this?");
    expect(p.messages[0].images).toBe(1);
  });

  it("openai developer message becomes system", () => {
    const p = parseRequestBody(
      J({
        model: "gpt-4o",
        developer: { content: "dev rules" },
        messages: [{ role: "user", content: "hi" }],
      }),
    );
    expect(p.system).toEqual(["dev rules"]);
  });
});

// Compile-time smoke: the exported view model stays structurally stable.
export type _ParsedRequestShapeCheck = ParsedRequest;
