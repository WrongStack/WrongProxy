// Visual presentation of upstream cache hits for a single request.
// WrongProxy only observes upstream cache behavior (Anthropic cache_read,
// OpenAI cached_tokens, Gemini cachedContent) — it does not implement its
// own response cache — so this is a faithful ratio of cached prompt tokens
// versus prompt tokens that were processed uncached.

import { formatRatio } from "@/lib/format";

type CacheSource =
  | { kind: "anthropic"; label: string; hint: string }
  | { kind: "openai"; label: string; hint: string }
  | { kind: "gemini"; label: string; hint: string }
  | { kind: "unknown"; label: string; hint: string };

// Infer which upstream surface emitted the cached-token count. Each
// provider has a distinct shape in the response body and/or usage object.
export function detectCacheSource(
  responseBody: string,
  provider?: string
): CacheSource {
  const parsed = tryParseJSON(responseBody);
  const usage = parsed?.usage ?? parsed?.usage_metadata;
  if (provider === "anthropic" || parsed?.content || usage?.cache_read_input_tokens != null) {
    const v = usage?.cache_read_input_tokens;
    return {
      kind: "anthropic",
      label: "Anthropic prompt cache",
      hint:
        typeof v === "number"
          ? `cache_read_input_tokens = ${v.toLocaleString()}`
          : "Reported as cache_read_input_tokens in usage",
    };
  }
  if (
    provider === "gemini" ||
    usage?.cachedContentTokenCount != null ||
    parsed?.cachedContent != null ||
    parsed?.modelVersion?.includes("gemini")
  ) {
    const v = usage?.cachedContentTokenCount;
    return {
      kind: "gemini",
      label: "Gemini cached content",
      hint:
        typeof v === "number"
          ? `cachedContentTokenCount = ${v.toLocaleString()}`
          : "Reported as cachedContentTokenCount in usage_metadata",
    };
  }
  if (
    provider === "openai" ||
    provider === "openai-compatible" ||
    usage?.prompt_tokens_details?.cached_tokens != null
  ) {
    const v = usage?.prompt_tokens_details?.cached_tokens;
    return {
      kind: "openai",
      label: provider === "openai-compatible" ? "OpenAI-compatible cached tokens" : "OpenAI cached tokens",
      hint:
        typeof v === "number"
          ? `prompt_tokens_details.cached_tokens = ${v.toLocaleString()}`
          : "Reported as prompt_tokens_details.cached_tokens",
    };
  }
  return {
    kind: "unknown",
    label: "Unknown cache source",
    hint: "Cached tokens reported but the provider/source couldn't be identified from the response body",
  };
}

export function CacheRatio({
  cached,
  prompt,
  write = 0,
  source,
  size = 96,
}: {
  cached: number;
  prompt: number;
  /** Anthropic-style cache WRITE tokens (an investment, not a hit). */
  write?: number;
  source?: CacheSource;
  size?: number;
}) {
  const safePrompt = Math.max(0, prompt);
  const safeCached = Math.min(Math.max(0, cached), safePrompt);
  const miss = safePrompt - safeCached;
  const ratio = safePrompt > 0 ? safeCached / safePrompt : 0;

  const stroke = 10;
  const r = (size - stroke) / 2;
  const c = 2 * Math.PI * r;
  const dash = c * ratio;
  const rest = c - dash;

  // Brand-violet for cached, neutral for miss so it reads at a glance.
  const hitColor = "oklch(0.62 0.20 295)";
  const missColor = "oklch(0.85 0.02 280)";

  const noData = safePrompt === 0;

  return (
    <div className="flex items-center gap-4">
      <div className="relative shrink-0" style={{ width: size, height: size }}>
        <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="-rotate-90">
          <circle
            cx={size / 2}
            cy={size / 2}
            r={r}
            fill="none"
            stroke={missColor}
            strokeWidth={stroke}
          />
          <circle
            cx={size / 2}
            cy={size / 2}
            r={r}
            fill="none"
            stroke={hitColor}
            strokeWidth={stroke}
            strokeLinecap="round"
            strokeDasharray={`${dash} ${rest}`}
            strokeDashoffset={0}
          />
        </svg>
        <div className="absolute inset-0 flex flex-col items-center justify-center">
          {noData ? (
            <span className="text-[11px] text-neutral-400">no data</span>
          ) : (
            <>
              <span className="text-base font-semibold tabular-nums tracking-tight">
                {formatRatio(ratio)}
              </span>
              <span className="text-[10px] uppercase tracking-wider text-neutral-500">hit</span>
            </>
          )}
        </div>
      </div>
      <div className="space-y-1.5 text-xs min-w-0 flex-1">
        <Row dot="oklch(0.62 0.20 295)" label="Cache hit" value={fmt(safeCached)} />
        <Row dot="oklch(0.85 0.02 280)" label="Prompt (miss)" value={fmt(miss)} />
        {write > 0 && (
          <Row dot="oklch(0.7 0.18 330)" label="Cache write" value={fmt(write)} />
        )}
        <div className="pt-1 border-t border-neutral-200/70 dark:border-neutral-800/70 text-[11px] text-neutral-500">
          {fmt(safePrompt)} prompt tokens
        </div>
        {source && safeCached > 0 && (
          <div
            className="pt-1.5 mt-1 border-t border-neutral-200/70 dark:border-neutral-800/70"
            title={source.hint}
          >
            <div className="text-[10px] uppercase tracking-wider text-neutral-500">
              Cache source
            </div>
            <div className="mt-0.5 inline-flex items-center gap-1.5">
              <SourceBadge kind={source.kind} />
              <span className="text-neutral-700 dark:text-neutral-200 font-medium">
                {source.label}
              </span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

function Row({ dot, label, value }: { dot: string; label: string; value: string }) {
  return (
    <div className="flex items-center gap-2">
      <span className="size-2 rounded-full shrink-0" style={{ background: dot }} />
      <span className="text-neutral-600 dark:text-neutral-300">{label}</span>
      <span className="ml-auto tabular-nums font-medium text-neutral-900 dark:text-neutral-100">
        {value}
      </span>
    </div>
  );
}

function SourceBadge({ kind }: { kind: CacheSource["kind"] }) {
  const map: Record<CacheSource["kind"], { dot: string; text: string }> = {
    anthropic: { dot: "oklch(0.72 0.16 70)", text: "Anthropic" },
    openai: { dot: "oklch(0.7 0.16 155)", text: "OpenAI" },
    gemini: { dot: "oklch(0.68 0.16 230)", text: "Gemini" },
    unknown: { dot: "oklch(0.7 0.02 280)", text: "?" },
  };
  const cfg = map[kind];
  return (
    <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-neutral-100 dark:bg-neutral-800 text-neutral-700 dark:text-neutral-300 border border-neutral-200 dark:border-neutral-700">
      <span className="size-1.5 rounded-full" style={{ background: cfg.dot }} />
      {cfg.text}
    </span>
  );
}

function fmt(n: number): string {
  if (!n) return "0";
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 2 : 1)}K`;
  return `${(n / 1_000_000).toFixed(2)}M`;
}

function tryParseJSON(s: string): any {
  if (!s) return null;
  try {
    return JSON.parse(s);
  } catch {
    return null;
  }
}
