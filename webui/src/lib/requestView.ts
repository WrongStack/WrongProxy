// Structured parsing of captured LLM request/response bodies into a
// provider-neutral view model. This is the single source of truth for the
// request viewer: OpenAI chat completions, Anthropic messages, and Gemini
// generateContent shapes (plus their SSE variants) all normalize to the same
// ChatMessage / ToolCallView / ParsedResponse structures.

import { unwrapSSE, isSseStream } from "@/lib/sse";

// ---------------------------------------------------------------------------
// View model types
// ---------------------------------------------------------------------------

export type ProviderShape = "openai" | "anthropic" | "gemini" | "unknown";

// Wire-shape hint derived from the request URL path — the most reliable
// discriminator, because the routing provider label can differ from the wire
// format (e.g. api.minimax.io/anthropic/v1/messages is an Anthropic-shaped
// relay reached through generic routing). Pure body heuristics stay as the
// fallback for paths that carry no shape signal.
export function shapeFromPath(path: string): ProviderShape {
  if (path.includes("/anthropic/") || /\/v\d+\/messages(\/|$|\?)/.test(path)) return "anthropic";
  if (path.includes("/chat/completions")) return "openai";
  if (/generateContent/.test(path)) return "gemini";
  return "unknown";
}

export type ToolCallView = {
  index: number;
  id?: string;
  name: string;
  args: unknown;
  /** Present when a matching tool result was found in the request body. */
  result?: string;
  status: "called" | "resulted";
  provider: "openai" | "anthropic";
};

export type ToolDef = {
  name: string;
  description?: string;
  parameters?: unknown;
};

export type ChatMessage = {
  role: string;
  text: string;
  reasoning?: string;
  toolCalls?: ToolCallView[];
  toolCallId?: string;
  images?: number;
  truncated?: boolean;
};

export type ParsedRequest = {
  shape: ProviderShape;
  model: string;
  stream: boolean;
  system: string[];
  messages: ChatMessage[];
  tools: ToolDef[];
  params: { key: string; value: string }[];
  thinking?: string;
};

export type ParsedResponse = {
  shape: ProviderShape;
  model?: string;
  text: string;
  reasoning?: string;
  toolCalls: ToolCallView[];
  finishReason?: string;
  usage?: {
    prompt?: number;
    completion?: number;
    cached?: number;
    cacheWrite?: number;
  };
};

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function tryParse(s: unknown): unknown {
  if (s == null) return null;
  if (typeof s !== "string") return s;
  try {
    return JSON.parse(s);
  } catch {
    return s;
  }
}

function asObject(v: unknown): Record<string, unknown> | null {
  if (v && typeof v === "object" && !Array.isArray(v)) {
    return v as Record<string, unknown>;
  }
  return null;
}

/** Flatten any content-shape (string | blocks[] | parts[]) to plain text; counts images. */
function flattenContent(content: unknown): { text: string; images: number } {
  if (content == null) return { text: "", images: 0 };
  if (typeof content === "string") return { text: content, images: 0 };
  if (Array.isArray(content)) {
    let images = 0;
    const parts: string[] = [];
    for (const b of content) {
      if (b == null) continue;
      if (typeof b === "string") {
        parts.push(b);
        continue;
      }
      const blk = b as Record<string, unknown>;
      switch (blk.type) {
        case "text":
          parts.push(String(blk.text ?? ""));
          break;
        case "thinking":
          parts.push(String(blk.thinking ?? blk.text ?? ""));
          break;
        case "tool_use":
          parts.push(`[tool_use ${blk.name ?? "?"}]`);
          break;
        case "tool_result":
          parts.push(`[tool_result ${blk.tool_use_id ?? "?"}]`);
          break;
        case "image_url":
        case "image":
        case "input_image":
          images++;
          break;
        default:
          // Gemini parts carry no `type`: {text: "..."} — surface the text
          // directly instead of stringifying the whole part.
          if (typeof blk.text === "string") {
            parts.push(blk.text);
          } else {
            try {
              parts.push(JSON.stringify(blk));
            } catch {
              /* skip */
            }
          }
      }
    }
    return { text: parts.filter(Boolean).join("\n"), images };
  }
  try {
    return { text: JSON.stringify(content), images: 0 };
  } catch {
    return { text: "", images: 0 };
  }
}

// ---------------------------------------------------------------------------
// Request parsing
// ---------------------------------------------------------------------------

export function parseRequestBody(body: string, pathHint?: string): ParsedRequest {
  const out: ParsedRequest = {
    shape: "unknown",
    model: "",
    stream: false,
    system: [],
    messages: [],
    tools: [],
    params: [],
  };
  const root = asObject(tryParse(body));
  if (!root) return out;

  if (Array.isArray(root.messages)) {
    // OpenAI chat completions OR Anthropic messages. The URL path is the
    // most reliable discriminator (api.minimax.io/anthropic/v1/messages is
    // an Anthropic-shaped relay); body heuristics only decide when the path
    // carries no shape signal.
    const hint = pathHint ? shapeFromPath(pathHint) : "unknown";
    const isAnthropic =
      hint === "anthropic" || (hint === "unknown" && detectAnthropicRequest(root));
    out.shape = isAnthropic ? "anthropic" : "openai";
    out.model = typeof root.model === "string" ? root.model : "";
    out.stream = root.stream === true;
    if (isAnthropic) {
      if (typeof root.system === "string") {
        out.system.push(root.system);
      } else if (Array.isArray(root.system)) {
        const { text } = flattenContent(root.system);
        if (text) out.system.push(text);
      }
      if (root.thinking != null) {
        out.thinking = JSON.stringify(root.thinking);
      }
    } else {
      const dev = asObject(root.developer) ?? asObject(root.system);
      if (dev) {
        const { text } = flattenContent(dev.content ?? dev.text ?? "");
        if (text) out.system.push(text);
      } else if (typeof root.system === "string") {
        out.system.push(root.system);
      }
    }
    for (const m of root.messages) {
      const mo = asObject(m);
      if (!mo) continue;
      // System-role messages inside the array are hoisted into system[] so
      // the timeline only carries the actual conversation.
      if (String(mo.role ?? "") === "system") {
        const { text } = flattenContent(mo.content);
        if (text) out.system.push(text);
        continue;
      }
      if (isAnthropic) {
        out.messages.push(...parseAnthropicMessages(m));
      } else {
        out.messages.push(parseOpenAIMessage(mo));
      }
    }
    out.tools = parseToolDefs(root.tools, out.shape);
    out.params = collectParams(root, ["model", "messages", "tools", "stream", "system", "developer", "thinking"]);
    return out;
  }

  if (Array.isArray(root.contents)) {
    // Gemini generateContent.
    out.shape = "gemini";
    out.model = typeof root.model === "string" ? root.model : "";
    if (typeof root.systemInstruction === "string") {
      out.system.push(root.systemInstruction);
    } else if (Array.isArray((root.systemInstruction as any)?.parts)) {
      const { text } = flattenContent((root.systemInstruction as any).parts);
      if (text) out.system.push(text);
    } else if (root.systemInstruction != null) {
      const { text } = flattenContent(root.systemInstruction);
      if (text) out.system.push(text);
    }
    for (const c of root.contents) {
      const cont = asObject(c);
      if (!cont) continue;
      const parts = Array.isArray(cont.parts) ? cont.parts : [];
      let text = "";
      let images = 0;
      const toolCalls: ToolCallView[] = [];
      let idx = 0;
      for (const p of parts) {
        const po = asObject(p) ?? {};
        if (typeof po.text === "string") text += po.text;
        if (po.inlineData || po.inline_data || po.fileData) images++;
        if (po.functionCall) {
          const fc = asObject(po.functionCall) ?? {};
          toolCalls.push({
            index: idx++,
            name: String(fc.name ?? "unknown"),
            args: fc.args ?? {},
            status: "called",
            provider: "openai", // Gemini tool shape renders like OpenAI's
          });
        }
      }
      out.messages.push({
        role: String(cont.role ?? "unknown"),
        text,
        images,
        toolCalls: toolCalls.length ? toolCalls : undefined,
      });
    }
    if (Array.isArray(root.tools)) {
      for (const t of root.tools) {
        const to = asObject(t) ?? {};
        for (const fd of Array.isArray(to.functionDeclarations) ? to.functionDeclarations : []) {
          const f = asObject(fd) ?? {};
          out.tools.push({
            name: String(f.name ?? "unknown"),
            description: typeof f.description === "string" ? f.description : undefined,
            parameters: f.parameters ?? undefined,
          });
        }
      }
    }
    out.params = collectParams(root, ["contents", "tools", "systemInstruction", "system_instruction"]);
    return out;
  }

  return out;
}

function detectAnthropicRequest(root: Record<string, unknown>): boolean {
  // Anthropic markers: top-level system as array-of-blocks, or content blocks
  // of Anthropic-only types (OpenAI multimodal arrays use text/image_url, so
  // "text" alone is not a discriminator; max_tokens alone is ambiguous).
  if (Array.isArray(root.system)) return true;
  const anthropicBlocks = new Set(["tool_use", "tool_result", "thinking", "redacted_thinking"]);
  for (const m of Array.isArray(root.messages) ? root.messages : []) {
    const c = (m as any)?.content;
    if (!Array.isArray(c)) continue;
    for (const b of c) {
      if (anthropicBlocks.has(String((b as any)?.type))) return true;
    }
  }
  return false;
}

/** One OpenAI-shaped message → one ChatMessage (assistant tool_calls inline). */
function parseOpenAIMessage(msg: Record<string, unknown>): ChatMessage {
  const role = String(msg.role ?? "unknown");
  const { text, images } = flattenContent(msg.content);
  const out: ChatMessage = { role, text, images: images || undefined };

  if (Array.isArray(msg.tool_calls)) {
    const calls: ToolCallView[] = [];
    msg.tool_calls.forEach((c: unknown, i: number) => {
      const co = asObject(c) ?? {};
      const fn = asObject(co.function) ?? {};
      calls.push({
        index: i,
        id: typeof co.id === "string" ? co.id : undefined,
        name: String(fn.name ?? "unknown"),
        args: tryParse(fn.arguments ?? "{}"),
        status: "called",
        provider: "openai",
      });
    });
    out.toolCalls = calls;
  }
  if (role === "tool") {
    out.toolCallId = typeof msg.tool_call_id === "string" ? msg.tool_call_id : undefined;
  }
  return out;
}

/**
 * One Anthropic-shaped message → ChatMessage[]. tool_result blocks become
 * their own role:"tool" entries (one per block) so response pairing and the
 * timeline both see them as first-class turns.
 */
function parseAnthropicMessages(m: unknown): ChatMessage[] {
  const msg = asObject(m) ?? {};
  const role = String(msg.role ?? "unknown");
  if (!Array.isArray(msg.content)) {
    const { text, images } = flattenContent(msg.content);
    return [{ role, text, images: images || undefined }];
  }
  const regular: unknown[] = [];
  const results: { id?: string; text: string }[] = [];
  const calls: ToolCallView[] = [];
  let ci = 0;
  for (const b of msg.content) {
    const blk = asObject(b);
    if (!blk) continue;
    if (blk.type === "tool_result") {
      results.push({
        id: typeof blk.tool_use_id === "string" ? blk.tool_use_id : undefined,
        text: flattenContent(blk.content).text,
      });
    } else if (blk.type === "tool_use") {
      calls.push({
        index: ci++,
        id: typeof blk.id === "string" ? blk.id : undefined,
        name: String(blk.name ?? "unknown"),
        args: blk.input ?? {},
        status: "called",
        provider: "anthropic",
      });
    } else {
      regular.push(b);
    }
  }
  const { text, images } = flattenContent(regular);
  const out: ChatMessage[] = [];
  // Assistant text/thinking + inline tool_use calls stay together.
  if (text || calls.length > 0 || regular.length > 0) {
    const base: ChatMessage = { role, text, images: images || undefined };
    if (calls.length) base.toolCalls = calls;
    out.push(base);
  }
  for (const r of results) {
    out.push({ role: "tool", text: r.text, toolCallId: r.id });
  }
  if (out.length === 0) {
    out.push({ role, text: "" });
  }
  return out;
}

function parseToolDefs(tools: unknown, shape: ProviderShape): ToolDef[] {
  if (!Array.isArray(tools)) return [];
  const out: ToolDef[] = [];
  for (const t of tools) {
    const to = asObject(t) ?? {};
    if (shape === "anthropic") {
      if (to.name) {
        out.push({
          name: String(to.name),
          description: typeof to.description === "string" ? to.description : undefined,
          parameters: to.input_schema ?? undefined,
        });
      }
    } else {
      const fn = asObject(to.function) ?? to;
      if (fn.name) {
        out.push({
          name: String(fn.name),
          description: typeof fn.description === "string" ? fn.description : undefined,
          parameters: fn.parameters ?? undefined,
        });
      }
    }
  }
  return out;
}

function collectParams(root: Record<string, unknown>, skip: string[]): ParsedRequest["params"] {
  const out: ParsedRequest["params"] = [];
  for (const [k, v] of Object.entries(root)) {
    if (skip.includes(k)) continue;
    if (v === null || v === undefined) continue;
    out.push({
      key: k,
      value: typeof v === "string" ? v : JSON.stringify(v),
    });
  }
  return out;
}

// ---------------------------------------------------------------------------
// Response parsing (incl. SSE)
// ---------------------------------------------------------------------------

export function parseResponseBody(body: string, requestBody?: string, pathHint?: string): ParsedResponse {
  const out: ParsedResponse = { shape: "unknown", text: "", toolCalls: [] };

  const parsedFrames = (() => {
    if (!body) return null;
    if (isSseStream(body)) {
      const { frames, changed } = unwrapSSE(body);
      return changed ? frames.map((f) => f.parsed ?? tryParse(f.raw)) : null;
    }
    const v = tryParse(body);
    return asObject(v) ? [v] : null;
  })();
  if (!parsedFrames) return out;

  // Tool results for pairing live in the request body.
  const req = requestBody ? parseRequestBody(requestBody) : null;
  const results = new Map<string, string>();
  if (req) {
    for (const m of req.messages) {
      if (m.role === "tool" && m.toolCallId) results.set(m.toolCallId, m.text);
    }
  }

  const first = asObject(parsedFrames[0]) ?? {};
  const hint = pathHint ? shapeFromPath(pathHint) : "unknown";
  if (Array.isArray(first.choices) || hint === "openai") {
    out.shape = "openai";
    mergeOpenAI(out, parsedFrames);
  } else if (Array.isArray(first.content) || first.type === "message_start" || hint === "anthropic") {
    out.shape = "anthropic";
    mergeAnthropic(out, parsedFrames);
  } else if (Array.isArray(first.candidates) || hint === "gemini") {
    out.shape = "gemini";
    mergeGemini(out, parsedFrames);
  }

  // Pair results.
  for (const tc of out.toolCalls) {
    if (tc.id && results.has(tc.id)) {
      tc.result = results.get(tc.id);
      tc.status = "resulted";
    }
  }
  return out;
}

function mergeOpenAI(out: ParsedResponse, frames: unknown[]) {
  let idx = 0;
  for (const f of frames) {
    const o = asObject(f);
    if (!o) continue;
    if (typeof o.model === "string") out.model = o.model;
    const choice = asObject(Array.isArray(o.choices) ? o.choices[0] : null);
    if (choice) {
      const msg = asObject(choice.message) ?? asObject(choice.delta);
      if (msg) {
        if (typeof msg.content === "string") out.text += msg.content;
        const rc = msg.reasoning_content ?? (asObject(msg.reasoning) ?? {}).content;
        if (typeof rc === "string") out.reasoning = (out.reasoning ?? "") + rc;
        if (Array.isArray(msg.tool_calls)) {
          for (const c of msg.tool_calls) {
            const co = asObject(c) ?? {};
            const fn = asObject(co.function) ?? {};
            const id = typeof co.id === "string" ? co.id : undefined;
            const name = typeof fn.name === "string" ? fn.name : undefined;
            const argFragment = typeof fn.arguments === "string" ? fn.arguments : "";
            // Streaming fragments identify themselves by index first, then id,
            // then name; a fragment with none of those continues the last call.
            const key = co.index != null ? `#${co.index}` : id ?? name ?? "";
            const target = key ? openAIToolAcc(out, key) : undefined;
            if (target) {
              // Existing call: fill in identity and accumulate the fragment.
              if (name && target.name === "unknown") target.name = name;
              if (id && !target.id) target.id = id;
              if (argFragment) target.args = String(target.args ?? "") + argFragment;
            } else if (id || name) {
              // New call: the fragment is the initial args (no re-append).
              const tc: AccToolCall = {
                index: idx++,
                id,
                name: name ?? "unknown",
                args: argFragment,
                status: "called",
                provider: "openai",
              };
              tc.accKey = key;
              out.toolCalls.push(tc);
            } else if (out.toolCalls.length > 0) {
              // Continuation fragment with no identity at all.
              const last = out.toolCalls[out.toolCalls.length - 1];
              if (argFragment) last.args = String(last.args ?? "") + argFragment;
            }
          }
        }
      }
      const fr = choice.finish_reason ?? choice.finishReason;
      if (typeof fr === "string" && fr) out.finishReason = fr;
    }
    const usage = asObject(o.usage);
    if (usage) {
      out.usage = {
        prompt: num(usage.prompt_tokens),
        completion: num(usage.completion_tokens),
        cached: num(asObject(usage.prompt_tokens_details)?.cached_tokens),
      };
    }
  }
  // Non-stream args are complete JSON; stream fragments need a parse pass.
  for (const tc of out.toolCalls) {
    if (typeof tc.args === "string") tc.args = tryParse(tc.args);
  }
}

// Tool-call accumulation keys ride on the view object (not exported).
type AccToolCall = ToolCallView & { accKey?: string };
function openAIToolAcc(out: ParsedResponse, key: string): AccToolCall | undefined {
  for (const tc of out.toolCalls) {
    const acc = tc as AccToolCall;
    if (acc.accKey === key) return acc;
  }
  return undefined;
}

function mergeAnthropic(out: ParsedResponse, frames: unknown[]) {
  for (const f of frames) {
    const o = asObject(f);
    if (!o) continue;
    // message_start nests the message (and its usage) one level down.
    const inner = asObject(o.message);
    if (inner && typeof inner.model === "string") out.model = inner.model;
    if (Array.isArray(o.content)) {
      for (const b of o.content) {
        const blk = asObject(b) ?? {};
        if (blk.type === "text" && typeof blk.text === "string") out.text += blk.text;
        if (blk.type === "thinking" && typeof blk.thinking === "string") {
          out.reasoning = (out.reasoning ?? "") + blk.thinking;
        }
        if (blk.type === "tool_use") {
          out.toolCalls.push({
            index: out.toolCalls.length,
            id: typeof blk.id === "string" ? blk.id : undefined,
            name: String(blk.name ?? "unknown"),
            args: blk.input ?? {},
            status: "called",
            provider: "anthropic",
          });
        }
      }
    }
    if (o.type === "content_block_start") {
      const cb = asObject(o.content_block) ?? {};
      if (cb.type === "tool_use") {
        out.toolCalls.push({
          index: out.toolCalls.length,
          id: typeof cb.id === "string" ? cb.id : undefined,
          name: String(cb.name ?? "unknown"),
          args: "",
          status: "called",
          provider: "anthropic",
        });
      }
    }
    if (o.type === "content_block_delta") {
      const d = asObject(o.delta) ?? {};
      if (d.type === "text_delta" && typeof d.text === "string") out.text += d.text;
      if (d.type === "thinking_delta" && typeof d.thinking === "string") {
        out.reasoning = (out.reasoning ?? "") + d.thinking;
      }
      if (d.type === "input_json_delta" && typeof d.partial_json === "string") {
        const last = out.toolCalls[out.toolCalls.length - 1];
        if (last) last.args = String(last.args ?? "") + d.partial_json;
      }
    }
    const usage = asObject(o.usage) ?? asObject(inner?.usage);
    if (usage) {
      const merged = { ...out.usage };
      const inTok = num(usage.input_tokens) ?? 0;
      const cacheRead = num(usage.cache_read_input_tokens) ?? 0;
      let cacheWrite = num(usage.cache_creation_input_tokens) ?? 0;
      const cc = asObject(usage.cache_creation);
      if (cc) {
        for (const v of Object.values(cc)) cacheWrite += Number(v) || 0;
      }
      if (usage.input_tokens != null || cacheRead || cacheWrite) {
        // Same normalization as the Go side: the denominator includes cache.
        merged.prompt = inTok + cacheRead + cacheWrite;
      }
      if (usage.output_tokens != null) merged.completion = num(usage.output_tokens);
      if (cacheRead) merged.cached = cacheRead;
      if (cacheWrite) merged.cacheWrite = cacheWrite;
      out.usage = merged;
    }
    if (o.type === "message_delta") {
      const d = asObject(o.delta) ?? {};
      if (typeof d.stop_reason === "string") out.finishReason = d.stop_reason;
    }
  }
  for (const tc of out.toolCalls) {
    if (typeof tc.args === "string") tc.args = tryParse(tc.args);
  }
}

function mergeGemini(out: ParsedResponse, frames: unknown[]) {
  for (const f of frames) {
    const o = asObject(f);
    if (!o) continue;
    if (typeof o.modelVersion === "string") out.model = o.modelVersion;
    const cand = asObject(Array.isArray(o.candidates) ? o.candidates[0] : null);
    if (cand) {
      const content = asObject(cand.content);
      for (const p of Array.isArray(content?.parts) ? content.parts : []) {
        const po = asObject(p) ?? {};
        if (typeof po.text === "string") out.text += po.text;
        if (typeof po.thought === "string") out.reasoning = (out.reasoning ?? "") + po.thought;
        if (po.functionCall) {
          const fc = asObject(po.functionCall) ?? {};
          out.toolCalls.push({
            index: out.toolCalls.length,
            name: String(fc.name ?? "unknown"),
            args: fc.args ?? {},
            status: "called",
            provider: "openai",
          });
        }
      }
      if (typeof cand.finishReason === "string") out.finishReason = cand.finishReason;
    }
    const um = asObject(o.usageMetadata);
    if (um) {
      out.usage = {
        prompt: num(um.promptTokenCount),
        completion: num(um.candidatesTokenCount),
        cached: num(um.cachedContentTokenCount),
      };
    }
  }
}

function num(v: unknown): number | undefined {
  if (v == null) return undefined;
  const n = Number(v);
  return Number.isFinite(n) ? n : undefined;
}
