import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { useMemo, useState } from "react";
import { api } from "@/lib/api";
import { fmtBytes, fmtNumber, fmtUSD, fmtDateTime, formatRatio, cn } from "@/lib/format";
import { Card, CardHeader } from "@/components/ui/card";
import { JsonView } from "@/components/JsonView";
import { CacheRatio, detectCacheSource } from "@/components/CacheRatio";
import { unwrapSSE } from "@/lib/sse";
import {
  parseRequestBody,
  parseResponseBody,
  type ChatMessage,
  type ToolCallView,
  type ParsedRequest,
  type ParsedResponse,
} from "@/lib/requestView";
import {
  ArrowLeft,
  Wrench,
  MessageSquare,
  Sparkles,
  ChevronDown,
  ChevronRight,
  CheckCircle2,
  Clock,
  User,
  Bot,
  Settings2,
  Brain,
  Paperclip,
  Braces,
  ListTree,
} from "lucide-react";

// Legacy type re-export: extractToolCalls is pinned by unit tests and kept
// verbatim below. The structured viewer uses requestView instead.
type ToolCall = {
  index: number;
  id?: string;
  name: string;
  args: any;
  result?: any;
  status: "called" | "resulted";
  provider: "openai" | "anthropic";
};

export function RequestDetail() {
  const { id } = useParams();
  const q = useQuery({
    queryKey: ["request", id],
    queryFn: () => api.request(id!),
    enabled: !!id,
    refetchInterval: 2_000,
  });

  // Hooks must run in the same order on every render. Empty bodies keep the
  // loading render cheap and deterministic (see hook-order comment history).
  const requestBody = q.data?.request.request_body ?? "";
  const responseBody = q.data?.request.response_body ?? "";
  const path = q.data?.request.path ?? "";
  const parsedReq = useMemo(() => parseRequestBody(requestBody, path), [requestBody, path]);
  const parsedResp = useMemo(
    () => parseResponseBody(responseBody, requestBody, path),
    [requestBody, responseBody, path],
  );

  if (q.isLoading) return <div className="text-neutral-500">Loading…</div>;
  if (!q.data) return <div className="text-neutral-500">Not found.</div>;

  const r = q.data.request;
  const events = q.data.events;

  return (
    <div className="space-y-6">
      <Link to="/requests" className="inline-flex items-center text-sm text-neutral-500 hover:text-brand-600">
        <ArrowLeft className="size-4 mr-1" /> back
      </Link>

      <header className="flex items-end justify-between gap-4">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight truncate">
            <span className="font-mono text-base text-neutral-500 mr-2">{r.method}</span>
            {r.path}
          </h1>
          <p className="text-sm text-neutral-500 dark:text-neutral-400 flex flex-wrap items-center gap-2">
            <span>{fmtDateTime(r.ts)}</span>
            <span>·</span>
            {/* Catalog identity leads; the routing label ("openai-compatible")
                alone is meaningless for Anthropic-shaped relays. */}
            <span>{r.catalog_provider || r.provider}</span>
            {r.catalog_provider && r.catalog_provider !== r.provider && (
              <span className="text-neutral-400 font-mono text-xs">↦{r.provider}</span>
            )}
            <span>·</span>
            <span className="font-mono">{r.catalog_model || r.model || "—"}</span>
            {r.model_family && (
              <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-violet-500/10 text-violet-700 dark:text-violet-300 border border-violet-500/20">
                {r.model_family}
              </span>
            )}
            {parsedReq.shape !== "unknown" && (
              <span
                className="text-[10px] px-1.5 py-0.5 rounded-full bg-sky-500/10 text-sky-700 dark:text-sky-300 border border-sky-500/20"
                title={`wire format: ${parsedReq.shape} (from request path + body)`}
              >
                {parsedReq.shape}
              </span>
            )}
          </p>
        </div>
        <span className={cn(
          "text-xs px-3 py-1 rounded-full shrink-0",
          r.status < 400 ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400" : "bg-rose-500/10 text-rose-700 dark:text-rose-400"
        )}>
          {r.status}
        </span>
      </header>

      <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
        <KPI label="Tokens" value={fmtNumber(r.prompt_tokens + r.completion_tokens)} sub={`${fmtNumber(r.prompt_tokens)} in / ${fmtNumber(r.completion_tokens)} out`} />
        <KPI label="Cost" value={fmtUSD(r.cost_usd)} sub={r.cached_tokens ? `${fmtNumber(r.cached_tokens)} cached` : "—"} />
        <KPI label="Latency" value={`${r.latency_ms} ms`} sub={`avg ${(r.bytes_out / 1024).toFixed(1)} KB out`} />
        <KPI label="Bytes" value={`${fmtBytes(r.bytes_in)} / ${fmtBytes(r.bytes_out)}`} sub="live" />
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <Card>
          <CardHeader title="Cache hit ratio" description="Upstream prompt cache (observed)" />
          <CacheRatio
            cached={r.cached_tokens}
            prompt={r.prompt_tokens}
            write={r.cache_write_tokens ?? 0}
            source={detectCacheSource(r.response_body, r.provider)}
          />
        </Card>

        <Card>
          <CardHeader title="Usage breakdown" description="Prompt / completion / cached / write" />
          <div className="space-y-3">
            <UsageRow label="Prompt" value={r.prompt_tokens} color="oklch(0.7 0.18 280)" />
            <UsageRow label="Completion" value={r.completion_tokens} color="oklch(0.75 0.18 200)" />
            <UsageRow
              label="Cached prompt"
              value={r.cached_tokens}
              color="oklch(0.62 0.20 295)"
              sub={r.prompt_tokens > 0 ? `${formatRatio(r.cached_tokens / r.prompt_tokens)} of prompt` : undefined}
            />
            {(r.cache_write_tokens ?? 0) > 0 && (
              <UsageRow
                label="Cache write"
                value={r.cache_write_tokens ?? 0}
                color="oklch(0.7 0.18 330)"
                sub="invested into the cache"
              />
            )}
            <div className="pt-3 mt-1 border-t border-neutral-200/70 dark:border-neutral-800/70 flex items-center justify-between text-xs">
              <span className="text-neutral-500">Total</span>
              <span className="font-semibold tabular-nums">
                {fmtNumber(r.prompt_tokens + r.completion_tokens)} tokens
              </span>
            </div>
          </div>
        </Card>

        <Card>
          <CardHeader title="Transfer" description="Bytes in / out" />
          <TransferBar bytesIn={r.bytes_in} bytesOut={r.bytes_out} />
          <dl className="mt-4 grid grid-cols-2 gap-3 text-xs">
            <div>
              <dt className="text-neutral-500 uppercase tracking-wider text-[10px]">Bytes in</dt>
              <dd className="mt-0.5 font-semibold tabular-nums">{fmtBytes(r.bytes_in)}</dd>
            </div>
            <div>
              <dt className="text-neutral-500 uppercase tracking-wider text-[10px]">Bytes out</dt>
              <dd className="mt-0.5 font-semibold tabular-nums">{fmtBytes(r.bytes_out)}</dd>
            </div>
            <div>
              <dt className="text-neutral-500 uppercase tracking-wider text-[10px]">Latency</dt>
              <dd className="mt-0.5 font-semibold tabular-nums">{r.latency_ms} ms</dd>
            </div>
            <div>
              <dt className="text-neutral-500 uppercase tracking-wider text-[10px]">Cost</dt>
              <dd className="mt-0.5 font-semibold tabular-nums">{fmtUSD(r.cost_usd)}</dd>
            </div>
          </dl>
        </Card>
      </div>

      {parsedResp.toolCalls.length > 0 && (
        <Card>
          <CardHeader
            title="Tool calls"
            description={`${parsedResp.toolCalls.length} function invocation${parsedResp.toolCalls.length === 1 ? "" : "s"} (assistant → result)`}
          />
          <ol className="space-y-3">
            {parsedResp.toolCalls.map((t) => (
              <ToolCallCard key={`${t.provider}-${t.id ?? t.index}-${t.index}`} t={t} />
            ))}
          </ol>
        </Card>
      )}

      <div className="grid grid-cols-1 xl:grid-cols-2 gap-6">
        <RequestPanel req={parsedReq} raw={requestBody} bytesIn={r.bytes_in} />
        <ResponsePanel resp={parsedResp} raw={responseBody} bytesOut={r.bytes_out} />
      </div>

      {events.length > 0 && (
        <Card>
          <CardHeader title="Event timeline" description={`${events.length} events captured`} />
          <ol className="relative border-l border-neutral-200 dark:border-neutral-800 ml-2 space-y-3">
            {events.slice(0, 50).map((e) => (
              <li key={e.id} className="ml-4">
                <span className="absolute -left-1.5 size-3 rounded-full bg-brand-500/30 border border-brand-500" />
                <div className="text-[11px] text-neutral-500">{fmtDateTime(e.ts)} · <span className="kbd">{e.kind}</span></div>
                <pre className="text-[11px] mt-1 text-neutral-600 dark:text-neutral-400 overflow-x-auto scroll-thin max-h-32">
                  {e.data.slice(0, 1000)}
                </pre>
              </li>
            ))}
          </ol>
        </Card>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Structured request / response panels
// ---------------------------------------------------------------------------

function RequestPanel({ req, raw, bytesIn }: { req: ParsedRequest; raw: string; bytesIn: number }) {
  const [mode, setMode] = useState<"structured" | "raw">("structured");
  const nothing = req.messages.length === 0 && req.system.length === 0 && req.tools.length === 0 && req.params.length === 0;
  return (
    <Card className="!p-0 overflow-hidden">
      <div className="px-5 pt-5 flex items-start justify-between gap-3">
        <CardHeader
          title="Request"
          description={`${req.shape === "unknown" ? "unparsed" : req.shape} · ${fmtBytes(bytesIn)}`}
          action={<MessageSquare className="size-4 text-neutral-400" />}
        />
        <ModeToggle mode={mode} onChange={setMode} />
      </div>
      <div className="px-5 pb-5">
        {mode === "raw" || nothing ? (
          <div className="bg-neutral-50 dark:bg-neutral-950/50 rounded-lg p-3 max-h-[28rem] overflow-auto scroll-thin">
            <JsonView body={raw} />
          </div>
        ) : (
          <div className="space-y-4">
            {req.system.length > 0 && (
              <Section icon={<Settings2 className="size-3.5" />} label="System">
                {req.system.map((s, i) => (
                  <p key={i} className="text-xs whitespace-pre-wrap break-words text-neutral-700 dark:text-neutral-300 border-l-2 border-neutral-300 dark:border-neutral-700 pl-3">
                    {s}
                  </p>
                ))}
              </Section>
            )}

            {req.params.length > 0 && (
              <Section icon={<Settings2 className="size-3.5" />} label="Parameters">
                <div className="flex flex-wrap gap-1.5">
                  {req.params.map((p) => (
                    <span key={p.key} className="text-[10px] font-mono px-2 py-1 rounded-md bg-neutral-100 dark:bg-neutral-800/70 border border-neutral-200 dark:border-neutral-700">
                      <span className="text-neutral-500">{p.key}</span>=<span className="text-neutral-800 dark:text-neutral-200">{truncateVal(p.value)}</span>
                    </span>
                  ))}
                </div>
              </Section>
            )}

            {req.tools.length > 0 && (
              <Section icon={<Wrench className="size-3.5" />} label={`Tools (${req.tools.length})`}>
                <div className="space-y-1.5">
                  {req.tools.map((t) => (
                    <details key={t.name} className="group rounded-lg border border-neutral-200 dark:border-neutral-800 bg-white dark:bg-neutral-950/60">
                      <summary className="flex items-center gap-2 px-3 py-2 cursor-pointer text-xs">
                        <Wrench className="size-3 text-violet-500" />
                        <span className="font-mono font-semibold text-violet-700 dark:text-violet-300">{t.name}</span>
                        {t.description && <span className="text-neutral-500 truncate">{t.description}</span>}
                      </summary>
                      <div className="px-3 pb-3 border-t border-neutral-200 dark:border-neutral-800 pt-2">
                        <div className="text-[10px] uppercase tracking-wider text-neutral-500 mb-1">Parameters</div>
                        <JsonView body={t.parameters ?? {}} />
                      </div>
                    </details>
                  ))}
                </div>
              </Section>
            )}

            {req.messages.length > 0 && (
              <Section icon={<ListTree className="size-3.5" />} label={`Conversation (${req.messages.length})`}>
                <ol className="space-y-2">
                  {req.messages.map((m, i) => (
                    <MessageBubble key={i} m={m} />
                  ))}
                </ol>
              </Section>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}

function ResponsePanel({ resp, raw, bytesOut }: { resp: ParsedResponse; raw: string; bytesOut: number }) {
  const [mode, setMode] = useState<"structured" | "raw">("structured");
  const nothing = !resp.text && !resp.reasoning && resp.toolCalls.length === 0;
  return (
    <Card className="!p-0 overflow-hidden">
      <div className="px-5 pt-5 flex items-start justify-between gap-3">
        <CardHeader
          title="Response"
          description={`${resp.shape === "unknown" ? "unparsed" : resp.shape}${resp.finishReason ? ` · ${resp.finishReason}` : ""} · ${fmtBytes(bytesOut)}`}
          action={<Sparkles className="size-4 text-neutral-400" />}
        />
        <ModeToggle mode={mode} onChange={setMode} />
      </div>
      <div className="px-5 pb-5">
        {mode === "raw" || nothing ? (
          <div className="bg-neutral-50 dark:bg-neutral-950/50 rounded-lg p-3 max-h-[28rem] overflow-auto scroll-thin">
            <JsonView body={raw} />
          </div>
        ) : (
          <div className="space-y-4">
            {resp.usage && (
              <div className="flex flex-wrap gap-1.5">
                <UsageChip label="prompt" value={resp.usage.prompt} />
                <UsageChip label="completion" value={resp.usage.completion} />
                {resp.usage.cached != null && resp.usage.cached > 0 && (
                  <UsageChip label="cached" value={resp.usage.cached} accent />
                )}
                {resp.usage.cacheWrite != null && resp.usage.cacheWrite > 0 && (
                  <UsageChip label="cache write" value={resp.usage.cacheWrite} />
                )}
              </div>
            )}
            {resp.reasoning && (
              <Section icon={<Brain className="size-3.5" />} label="Reasoning">
                <p className="text-xs whitespace-pre-wrap break-words italic text-neutral-500 dark:text-neutral-400 border-l-2 border-violet-400/40 pl-3 max-h-48 overflow-auto scroll-thin">
                  {resp.reasoning}
                </p>
              </Section>
            )}
            {resp.text && (
              <Section icon={<Bot className="size-3.5" />} label="Assistant">
                <p className="text-sm whitespace-pre-wrap break-words">{resp.text}</p>
              </Section>
            )}
            {resp.toolCalls.length > 0 && (
              <Section icon={<Wrench className="size-3.5" />} label={`Tool calls (${resp.toolCalls.length})`}>
                <ol className="space-y-2">
                  {resp.toolCalls.map((t) => (
                    <InlineToolCall key={`${t.id ?? t.index}`} t={t} />
                  ))}
                </ol>
              </Section>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}

function ModeToggle({ mode, onChange }: { mode: "structured" | "raw"; onChange: (m: "structured" | "raw") => void }) {
  return (
    <div className="inline-flex rounded-md border border-neutral-200 dark:border-neutral-700 text-[10px] overflow-hidden shrink-0 mt-1">
      <button
        type="button"
        onClick={() => onChange("structured")}
        className={cn(
          "px-2 py-1 inline-flex items-center gap-1",
          mode === "structured" ? "bg-brand-500/10 text-brand-700 dark:text-brand-300" : "text-neutral-500 hover:text-neutral-700 dark:hover:text-neutral-300",
        )}
      >
        <ListTree className="size-3" /> Structured
      </button>
      <button
        type="button"
        onClick={() => onChange("raw")}
        className={cn(
          "px-2 py-1 inline-flex items-center gap-1",
          mode === "raw" ? "bg-brand-500/10 text-brand-700 dark:text-brand-300" : "text-neutral-500 hover:text-neutral-700 dark:hover:text-neutral-300",
        )}
      >
        <Braces className="size-3" /> Raw
      </button>
    </div>
  );
}

function Section({ icon, label, children }: { icon: React.ReactNode; label: string; children: React.ReactNode }) {
  return (
    <section>
      <div className="flex items-center gap-1.5 text-[10px] uppercase tracking-wider text-neutral-500 mb-2">
        {icon}
        {label}
      </div>
      {children}
    </section>
  );
}

const roleStyles: Record<string, string> = {
  user: "bg-sky-500/5 border-sky-500/20",
  assistant: "bg-violet-500/5 border-violet-500/20",
  tool: "bg-amber-500/5 border-amber-500/20",
  model: "bg-violet-500/5 border-violet-500/20",
};
const roleIcons: Record<string, React.ReactNode> = {
  user: <User className="size-3" />,
  assistant: <Bot className="size-3" />,
  tool: <Wrench className="size-3" />,
  model: <Bot className="size-3" />,
};

function MessageBubble({ m }: { m: ChatMessage }) {
  const style = roleStyles[m.role] ?? "bg-neutral-500/5 border-neutral-500/20";
  return (
    <li className={cn("rounded-lg border px-3 py-2", style)}>
      <div className="flex items-center gap-2 text-[10px] uppercase tracking-wider text-neutral-500 mb-1">
        {roleIcons[m.role]}
        <span>{m.role}</span>
        {m.toolCallId && <span className="font-mono normal-case text-amber-600 dark:text-amber-400">id={m.toolCallId}</span>}
        {m.images ? (
          <span className="inline-flex items-center gap-1 normal-case text-neutral-400">
            <Paperclip className="size-3" />
            {m.images} attachment{m.images > 1 ? "s" : ""}
          </span>
        ) : null}
      </div>
      {m.text && (
        <p className={cn(
          "text-xs whitespace-pre-wrap break-words",
          m.role === "tool" ? "font-mono text-neutral-600 dark:text-neutral-400" : "text-neutral-800 dark:text-neutral-200",
        )}>
          {m.text}
        </p>
      )}
      {m.toolCalls && m.toolCalls.length > 0 && (
        <div className="mt-2 space-y-1.5">
          {m.toolCalls.map((tc) => (
            <div key={tc.id ?? tc.index} className="rounded-md bg-white/60 dark:bg-neutral-950/40 border border-neutral-200 dark:border-neutral-800 px-2.5 py-1.5">
              <div className="flex items-center gap-2 text-[11px]">
                <Wrench className="size-3 text-violet-500" />
                <span className="font-mono font-semibold text-violet-700 dark:text-violet-300">{tc.name}</span>
                {tc.id && <span className="font-mono text-neutral-400">{tc.id}</span>}
              </div>
              <div className="mt-1 text-[10px] text-neutral-500">
                <JsonView body={tc.args} />
              </div>
            </div>
          ))}
        </div>
      )}
    </li>
  );
}

function InlineToolCall({ t }: { t: ToolCallView }) {
  const [open, setOpen] = useState(true);
  return (
    <li className="rounded-lg border border-neutral-200 dark:border-neutral-800 bg-white dark:bg-neutral-950/60 overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-3 px-3 py-2 text-left hover:bg-neutral-100/60 dark:hover:bg-neutral-800/40"
      >
        {open ? <ChevronDown className="size-3.5 text-neutral-400" /> : <ChevronRight className="size-3.5 text-neutral-400" />}
        <span className="text-[10px] font-mono tabular-nums text-neutral-400 w-5 text-right">#{t.index}</span>
        <Wrench className="size-3.5 text-violet-500" />
        <span className="font-mono text-xs font-semibold text-violet-700 dark:text-violet-300">{t.name}</span>
        {t.id && <span className="text-[10px] text-neutral-400 font-mono">{t.id}</span>}
        <span className="ml-auto">{t.status === "resulted" ? <StatusBadge status="resulted" /> : <StatusBadge status="called" />}</span>
      </button>
      {open && (
        <div className="border-t border-neutral-200 dark:border-neutral-800 px-3 py-2 space-y-2">
          <div>
            <div className="text-[10px] uppercase tracking-wider text-neutral-500 mb-1">Arguments</div>
            <div className="rounded-md p-2 border border-neutral-200 dark:border-neutral-800 bg-neutral-50 dark:bg-neutral-950/50">
              <JsonView body={t.args} />
            </div>
          </div>
          {t.result !== undefined && (
            <div>
              <div className="text-[10px] uppercase tracking-wider text-neutral-500 mb-1">Result</div>
              <div className="rounded-md p-2 border border-neutral-200 dark:border-neutral-800 bg-neutral-50 dark:bg-neutral-950/50">
                <JsonView body={t.result} />
              </div>
            </div>
          )}
        </div>
      )}
    </li>
  );
}

function UsageChip({ label, value, accent }: { label: string; value?: number; accent?: boolean }) {
  if (value == null) return null;
  return (
    <span className={cn(
      "text-[10px] px-2 py-1 rounded-md font-mono border",
      accent
        ? "bg-violet-500/10 border-violet-500/20 text-violet-700 dark:text-violet-300"
        : "bg-neutral-100 dark:bg-neutral-800/70 border-neutral-200 dark:border-neutral-700 text-neutral-700 dark:text-neutral-300",
    )}>
      {label} {value.toLocaleString()}
    </span>
  );
}

function truncateVal(v: string, n = 40): string {
  return v.length > n ? v.slice(0, n) + "…" : v;
}

// ---------------------------------------------------------------------------
// Legacy: extractToolCalls (kept verbatim; pinned by unit tests)
// ---------------------------------------------------------------------------

// Extract tool calls from a request+response pair. Supports OpenAI chat
// completions (assistant tool_calls, with results in a parallel user
// `role:"tool"` content array) and Anthropic messages (content blocks of
// type tool_use paired with tool_result blocks by id).
// Exported for unit tests. Not part of the public component API.
export function extractToolCalls(requestBody: string, responseBody: string): ToolCall[] {
  const out: ToolCall[] = [];
  let idx = 0;

  const respParsed = asObject(tryParse(responseBody));

  // OpenAI path: response.choices[0].message.tool_calls[]
  const oaCalls = (respParsed as any)?.choices?.[0]?.message?.tool_calls;
  if (Array.isArray(oaCalls) && oaCalls.length > 0) {
    const reqParsed = asObject(tryParse(requestBody));
    const oaResults = new Map<string, unknown>();
    if (Array.isArray((reqParsed as any)?.messages)) {
      for (const m of (reqParsed as any).messages) {
        if (m?.role === "tool" && m?.tool_call_id) {
          oaResults.set(m.tool_call_id, tryParse(m.content ?? ""));
        }
      }
    }
    for (const c of oaCalls) {
      const args = tryParse(c?.function?.arguments ?? "{}");
      const result = c?.id ? oaResults.get(c.id) : undefined;
      out.push({
        index: idx++,
        id: c?.id,
        name: c?.function?.name ?? "unknown",
        args,
        result,
        status: result !== undefined ? "resulted" : "called",
        provider: "openai",
      });
    }
    return out;
  }

  // Anthropic path: response.content[] with type=tool_use blocks
  const anContent = (respParsed as any)?.content;
  if (Array.isArray(anContent) && anContent.some((b: any) => b?.type === "tool_use")) {
    const reqParsed = asObject(tryParse(requestBody));
    const anResults = new Map<string, string>();
    if (Array.isArray((reqParsed as any)?.messages)) {
      for (const m of (reqParsed as any).messages) {
        if (Array.isArray(m?.content)) {
          for (const b of m.content) {
            if (b?.type === "tool_result" && b?.tool_use_id) {
              anResults.set(b.tool_use_id, anthropicContentToString(b.content));
            }
          }
        }
      }
    }
    for (const b of anContent) {
      if (b?.type !== "tool_use") continue;
      const result = b?.id ? anResults.get(b.id) : undefined;
      out.push({
        index: idx++,
        id: b?.id,
        name: b?.name ?? "unknown",
        args: b?.input ?? {},
        result,
        status: result !== undefined ? "resulted" : "called",
        provider: "anthropic",
      });
    }
    return out;
  }

  // Streaming / SSE responses: recover from concatenated data: frames.
  const { frames, changed } = unwrapSSE(responseBody);
  if (changed) {
    const seen = new Set<string>();
    const accept = (key: string, tc: ToolCall) => {
      if (seen.has(key)) return;
      seen.add(key);
      out.push(tc);
    };

    for (const f of frames) {
      const pieces = f.parsed !== undefined ? f.parsed : tryParse(f.raw);
      const arr = Array.isArray(pieces) ? pieces : [pieces];
      for (const piece of arr) {
        if (!piece || typeof piece !== "object") continue;
        const oaCalls2 =
          piece?.choices?.[0]?.delta?.tool_calls ?? piece?.choices?.[0]?.message?.tool_calls;
        if (Array.isArray(oaCalls2)) {
          for (const c of oaCalls2) {
            if (!c?.function?.name) continue;
            const args = tryParse(c.function.arguments ?? "{}");
            const key = `openai:${c?.id ?? ""}:${c.function.name}:${stableStringify(args)}`;
            accept(key, {
              index: idx++,
              id: c?.id,
              name: c.function.name,
              args,
              status: "called",
              provider: "openai",
            });
          }
        }
        const anContent2 = piece?.content;
        if (Array.isArray(anContent2)) {
          for (const b of anContent2) {
            if (b?.type === "tool_use") {
              const args = b?.input ?? {};
              const key = `anthropic:${b?.id ?? ""}:${b?.name ?? "unknown"}:${stableStringify(args)}`;
              accept(key, {
                index: idx++,
                id: b?.id,
                name: b?.name ?? "unknown",
                args,
                status: "called",
                provider: "anthropic",
              });
            }
          }
        }
      }
    }
  }

  return out;
}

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

function stableStringify(v: unknown): string {
  try {
    return JSON.stringify(v, (_k, val) => {
      if (val && typeof val === "object" && !Array.isArray(val)) {
        const out: Record<string, unknown> = {};
        for (const k of Object.keys(val as Record<string, unknown>).sort()) {
          out[k] = (val as Record<string, unknown>)[k];
        }
        return out;
      }
      return val;
    });
  } catch {
    return String(v);
  }
}

function anthropicContentToString(content: unknown): string {
  if (content == null) return "";
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    return content
      .map((b: any) => {
        if (b == null) return "";
        if (typeof b === "string") return b;
        if (b?.type === "text" && typeof b?.text === "string") return b.text;
        if (b?.type === "tool_use_error" && typeof b?.error === "string") return `[tool_use_error] ${b.error}`;
        try {
          return JSON.stringify(b);
        } catch {
          return "";
        }
      })
      .filter(Boolean)
      .join("\n");
  }
  try {
    return JSON.stringify(content);
  } catch {
    return "";
  }
}

// ---------------------------------------------------------------------------
// Small shared pieces
// ---------------------------------------------------------------------------

function KPI({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <Card className="!p-4">
      <div className="text-[11px] uppercase tracking-wider text-neutral-500">{label}</div>
      <div className="mt-1.5 text-xl font-semibold tabular-nums tracking-tight">{value}</div>
      {sub && <div className="mt-1 text-[11px] text-neutral-500">{sub}</div>}
    </Card>
  );
}

function UsageRow({
  label,
  value,
  color,
  sub,
}: {
  label: string;
  value: number;
  color: string;
  sub?: string;
}) {
  return (
    <div>
      <div className="flex items-center justify-between text-xs">
        <span className="inline-flex items-center gap-2 text-neutral-600 dark:text-neutral-300">
          <span className="size-2 rounded-full" style={{ background: color }} />
          {label}
        </span>
        <span className="font-semibold tabular-nums">{fmtNumber(value)}</span>
      </div>
      {sub && <div className="mt-0.5 ml-4 text-[10px] text-neutral-500">{sub}</div>}
    </div>
  );
}

function TransferBar({ bytesIn, bytesOut }: { bytesIn: number; bytesOut: number }) {
  const total = Math.max(1, bytesIn + bytesOut);
  const inPct = (bytesIn / total) * 100;
  return (
    <div>
      <div className="h-3 w-full rounded-full overflow-hidden bg-neutral-100 dark:bg-neutral-800/70 flex">
        <div
          className="h-full"
          style={{ width: `${inPct}%`, background: "oklch(0.7 0.18 200)" }}
          title={`in ${fmtBytes(bytesIn)}`}
        />
        <div
          className="h-full"
          style={{ width: `${100 - inPct}%`, background: "oklch(0.62 0.20 295)" }}
          title={`out ${fmtBytes(bytesOut)}`}
        />
      </div>
      <div className="mt-2 flex items-center justify-between text-[11px] text-neutral-500">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full" style={{ background: "oklch(0.7 0.18 200)" }} />
          in {fmtBytes(bytesIn)}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full" style={{ background: "oklch(0.62 0.20 295)" }} />
          out {fmtBytes(bytesOut)}
        </span>
      </div>
    </div>
  );
}

function ToolCallCard({ t }: { t: ToolCallView }) {
  const [open, setOpen] = useState(true);
  return (
    <li className="rounded-xl border border-neutral-200 dark:border-neutral-800 bg-neutral-50/40 dark:bg-neutral-900/40 overflow-hidden">
      <button
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-3 px-4 py-3 text-left hover:bg-neutral-100/60 dark:hover:bg-neutral-800/40"
      >
        {open ? <ChevronDown className="size-3.5 text-neutral-400" /> : <ChevronRight className="size-3.5 text-neutral-400" />}
        <span className="text-[10px] font-mono tabular-nums text-neutral-400 w-6 text-right">#{t.index}</span>
        <Wrench className="size-4 text-violet-500" />
        <span className="font-mono text-xs font-semibold text-violet-700 dark:text-violet-300">
          {t.name}
        </span>
        {t.id && <span className="text-[10px] text-neutral-400 font-mono">id={t.id}</span>}
        <span className="ml-auto">
          <StatusBadge status={t.status} />
        </span>
      </button>
      {open && (
        <div className="border-t border-neutral-200 dark:border-neutral-800 px-4 py-3 space-y-3">
          <div>
            <div className="text-[10px] uppercase tracking-wider text-neutral-500 mb-1.5">Arguments</div>
            <div className="bg-white dark:bg-neutral-950/60 rounded-lg p-3 border border-neutral-200 dark:border-neutral-800">
              <JsonView body={JSON.stringify(t.args ?? {}, null, 2)} />
            </div>
          </div>
          {t.result !== undefined && (
            <div>
              <div className="text-[10px] uppercase tracking-wider text-neutral-500 mb-1.5">Result</div>
              <div className="bg-white dark:bg-neutral-950/60 rounded-lg p-3 border border-neutral-200 dark:border-neutral-800">
                <JsonView body={t.result} />
              </div>
            </div>
          )}
        </div>
      )}
    </li>
  );
}

function StatusBadge({ status }: { status: ToolCall["status"] }) {
  if (status === "resulted") {
    return (
      <span className="inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded-full bg-emerald-500/10 text-emerald-700 dark:text-emerald-400">
        <CheckCircle2 className="size-3" /> result
      </span>
    );
  }
  if (status === "called") {
    return (
      <span className="inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded-full bg-amber-500/10 text-amber-700 dark:text-amber-400">
        <Clock className="size-3" /> pending
      </span>
    );
  }
  return null;
}
