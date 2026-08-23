import { useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { BarChart, Bar, XAxis, YAxis, Tooltip, ResponsiveContainer, CartesianGrid } from "recharts";
import { api, type RequestRow } from "@/lib/api";
import { fmtBytes, fmtNumber, fmtTimeAgo, fmtUSD, fmtDateTime, formatRatio, cn } from "@/lib/format";
import { Card } from "@/components/ui/card";
import { ChevronRight } from "lucide-react";

const providerDot: Record<string, string> = {
  openai: "bg-emerald-500",
  anthropic: "bg-amber-500",
  gemini: "bg-sky-500",
  "openai-compatible": "bg-violet-500",
};

// Latency histogram bins (millisecond buckets). Chosen to spread the typical
// provider response time distribution: fast replies sit in the 0-100ms bucket,
// streaming live responses in 100-1000, slow/failed in 2000+.
const LATENCY_BINS: { label: string; min: number; max: number }[] = [
  { label: "<100ms",  min: 0,    max: 100 },
  { label: "100-500", min: 100,  max: 500 },
  { label: "500-1k",  min: 500,  max: 1000 },
  { label: "1-2k",    min: 1000, max: 2000 },
  { label: "2-5k",    min: 2000, max: 5000 },
  { label: ">5k",     min: 5000, max: Number.POSITIVE_INFINITY },
];

function latencyHistogram(rows: RequestRow[]) {
  return LATENCY_BINS.map((bin) => ({
    bucket: bin.label,
    count: rows.filter((r) => r.latency_ms >= bin.min && r.latency_ms < bin.max).length,
  }));
}

export function Requests() {
  const [params, setParams] = useSearchParams();
  const provider = params.get("provider") ?? "";
  const model = params.get("model") ?? "";

  const q = useQuery({
    queryKey: ["requests", provider, model],
    queryFn: () => api.requests(200, 0, provider, model),
    refetchInterval: 3_000,
  });

  // Distinct provider labels seen in history (catalog identity first, routing
  // provider as fallback) — keeps the filter in sync with the row labels, so
  // catalog providers like minimax / zai-coding-plan are filterable.
  const provQ = useQuery({
    queryKey: ["providers"],
    queryFn: api.providers,
    refetchInterval: 60_000,
    staleTime: 30_000,
  });

  const rows = q.data?.requests ?? [];
  const providerOptions = provQ.data?.providers ?? [];

  return (
    <div className="space-y-6">
      <header className="flex items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Requests</h1>
          <p className="text-sm text-neutral-500 dark:text-neutral-400">
            {rows.length === 0 ? "No requests yet" : `${rows.length} recent requests`}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <select
            aria-label="Filter by provider"
            className="text-sm bg-white dark:bg-neutral-900 border border-neutral-200 dark:border-neutral-800 rounded-lg px-2 py-1.5 max-w-56"
            value={provider}
            onChange={(e) => {
              const np = new URLSearchParams(params);
              if (e.target.value) np.set("provider", e.target.value);
              else np.delete("provider");
              setParams(np);
            }}
          >
            <option value="">All providers</option>
            {/* A persisted ?provider=X whose rows no longer exist (e.g. backfill
                rewrote their catalog_provider) has no option to match. Render it
                as a fallback so the control never silently shows "All" while the
                query still filters — the visible state must equal the query. */}
            {provider && !providerOptions.some((p) => p.label === provider) && (
              <option value={provider}>{provider}</option>
            )}
            {providerOptions.map((p) => (
              <option key={p.label} value={p.label}>
                {p.label} ({p.count})
              </option>
            ))}
          </select>
        </div>
      </header>

      {rows.length > 0 && (
        <Card>
          <div className="flex items-end justify-between mb-3">
            <div>
              <h3 className="text-sm font-semibold tracking-tight">Latency distribution</h3>
              <p className="text-xs text-neutral-500 mt-0.5">
                {rows.length} recent requests bucketed by response time.
              </p>
            </div>
          </div>
          <div className="h-48">
            <ResponsiveContainer>
              <BarChart data={latencyHistogram(rows)} margin={{ top: 5, right: 12, bottom: 0, left: -16 }}>
                <CartesianGrid stroke="rgba(127,127,127,0.15)" strokeDasharray="3 3" vertical={false} />
                <XAxis dataKey="bucket" stroke="#888" fontSize={11} />
                <YAxis allowDecimals={false} stroke="#888" fontSize={11} />
                <Tooltip
                  contentStyle={{ background: "rgba(20,20,30,0.95)", border: "1px solid #333", borderRadius: 8 }}
                  cursor={{ fill: "rgba(127,127,127,0.08)" }}
                  formatter={(v) => fmtNumber(Number(v ?? 0))}
                />
                <Bar dataKey="count" fill="oklch(0.68 0.16 280)" radius={[4, 4, 0, 0]} />
              </BarChart>
            </ResponsiveContainer>
          </div>
        </Card>
      )}

      <Card className="!p-0 overflow-hidden">
        <table className="w-full text-sm">
          <thead className="bg-neutral-50 dark:bg-neutral-900/60 text-[11px] uppercase tracking-wider text-neutral-500">
            <tr>
              <th className="text-left px-4 py-3">When</th>
              <th className="text-left px-4 py-3">Provider</th>
              <th className="text-left px-4 py-3">Model</th>
              <th className="text-right px-4 py-3">Tokens</th>
              <th className="text-right px-4 py-3">Cost</th>
              <th className="text-right px-4 py-3">Latency</th>
              <th className="text-right px-4 py-3">Bytes</th>
              <th className="text-right px-4 py-3">Cached</th>
              <th className="text-right px-4 py-3">Status</th>
              <th />
            </tr>
          </thead>
          <tbody className="divide-y divide-neutral-100 dark:divide-neutral-800">
            {rows.map((r) => <Row key={r.id} r={r} />)}
            {rows.length === 0 && (
              <tr>
                <td colSpan={10} className="text-center py-12 text-neutral-500">
                  Hit <span className="kbd">/proxy/api.openai.com/v1/chat/completions</span> to populate.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </Card>
    </div>
  );
}

function Row({ r }: { r: RequestRow }) {
  const tokens = r.prompt_tokens + r.completion_tokens;
  // Catalog identity (models.dev) is the meaningful label; routing provider is
  // the fallback for unmatched relays.
  const providerLabel = r.catalog_provider || r.provider;
  return (
    <tr className="hover:bg-neutral-50 dark:hover:bg-neutral-900/40 transition-colors">
      <td className="px-4 py-2.5 whitespace-nowrap text-neutral-600 dark:text-neutral-400" title={fmtDateTime(r.ts)}>
        {fmtTimeAgo(r.ts)}
      </td>
      <td className="px-4 py-2.5">
        <span className="inline-flex items-center gap-2" title={r.catalog_provider ? `models.dev: ${r.catalog_provider}` : `route: ${r.provider}`}>
          <span className={cn("size-2 rounded-full", providerDot[providerLabel] ?? "bg-neutral-400")} />
          <span className="truncate max-w-32">{providerLabel}</span>
          {r.catalog_provider && r.catalog_provider !== r.provider && (
            <span className="text-[10px] text-neutral-400 font-mono" title={`routing: ${r.provider}`}>↦{r.provider}</span>
          )}
        </span>
      </td>
      <td className="px-4 py-2.5 font-mono text-xs">
        <span className="inline-flex items-center gap-1.5">
          <span className="truncate max-w-48" title={r.catalog_model || r.model}>{r.catalog_model || r.model || "—"}</span>
          {r.model_family && (
            <span className="shrink-0 text-[10px] px-1.5 py-0.5 rounded-full bg-violet-500/10 text-violet-700 dark:text-violet-300 border border-violet-500/20" title={`family: ${r.model_family}`}>
              {r.model_family}
            </span>
          )}
        </span>
      </td>
      <td className="px-4 py-2.5 text-right tabular-nums">{fmtNumber(tokens)}</td>
      <td className="px-4 py-2.5 text-right tabular-nums">{fmtUSD(r.cost_usd)}</td>
      <td className="px-4 py-2.5 text-right tabular-nums">{r.latency_ms} ms</td>
      <td className="px-4 py-2.5 text-right tabular-nums text-neutral-500">
        {fmtBytes(r.bytes_in)} / {fmtBytes(r.bytes_out)}
      </td>
      <td className="px-4 py-2.5 text-right">
        <CachePill cached={r.cached_tokens} prompt={r.prompt_tokens} />
      </td>
      <td className="px-4 py-2.5 text-right">
        <span
          className={cn(
            "text-[11px] px-2 py-0.5 rounded-full",
            r.status < 400
              ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
              : "bg-rose-500/10 text-rose-700 dark:text-rose-400"
          )}
        >
          {r.status}
        </span>
      </td>
      <td className="px-2 py-2.5">
        <Link to={`/requests/${r.id}`} className="inline-flex items-center text-neutral-400 hover:text-brand-600">
          <ChevronRight className="size-4" />
        </Link>
      </td>
    </tr>
  );
}

// Compact visual cache-hit indicator for the requests list. Mirrors the
// per-request donut in CacheRatio but at row density: a 16px ring + percent.
function CachePill({ cached, prompt }: { cached: number; prompt: number }) {
  const safePrompt = Math.max(0, prompt);
  const safeCached = Math.min(Math.max(0, cached), safePrompt);
  const ratio = safePrompt > 0 ? safeCached / safePrompt : 0;
  if (safePrompt === 0) return <span className="text-neutral-400">—</span>;
  const size = 18;
  const stroke = 3;
  const r = (size - stroke) / 2;
  const c = 2 * Math.PI * r;
  const dash = c * ratio;
  const rest = c - dash;
  const hit = ratio > 0;
  return (
    <span
      className="inline-flex items-center gap-1.5 align-middle"
      title={`${safeCached} / ${safePrompt} prompt tokens served from upstream cache`}
    >
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="-rotate-90">
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="oklch(0.88 0.02 280)" strokeWidth={stroke} />
        {hit && (
          <circle
            cx={size / 2}
            cy={size / 2}
            r={r}
            fill="none"
            stroke="oklch(0.62 0.20 295)"
            strokeWidth={stroke}
            strokeLinecap="round"
            strokeDasharray={`${dash} ${rest}`}
          />
        )}
      </svg>
      <span className={cn("text-[11px] tabular-nums", hit ? "text-violet-700 dark:text-violet-300" : "text-neutral-400")}>
        {formatRatio(ratio)}
      </span>
    </span>
  );
}
