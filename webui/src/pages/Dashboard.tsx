import { useQuery } from "@tanstack/react-query";
import { api, type Stats, type CacheStatsRow } from "@/lib/api";
import { fmtNumber, fmtUSD, formatRatio } from "@/lib/format";
import {
  AreaChart, Area, XAxis, YAxis, CartesianGrid, Tooltip, ResponsiveContainer,
} from "recharts";
import { Card, CardHeader } from "@/components/ui/card";
import { Coins, Cpu, Gauge, Timer, Zap, Database, ArrowDownRight } from "lucide-react";

export function Dashboard() {
  const stats = useQuery({ queryKey: ["stats"], queryFn: api.stats, refetchInterval: 5_000 });
  const ts = useQuery({ queryKey: ["ts", 24], queryFn: () => api.timeseries(24), refetchInterval: 10_000 });
  const cache = useQuery({ queryKey: ["cache", 0], queryFn: () => api.cacheStats(0), refetchInterval: 15_000 });

  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Dashboard</h1>
        <p className="text-sm text-neutral-500 dark:text-neutral-400">
          Live overview of every request passing through WrongProxy.
        </p>
      </header>

      <KPIRow stats={stats.data} />

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <Card className="lg:col-span-2">
          <CardHeader title="Token throughput (24h)" description="Prompt + completion tokens per hour" />
          <div className="h-72">
            <ResponsiveContainer>
              <AreaChart data={ts.data?.buckets ?? []}>
                <defs>
                  <linearGradient id="g-prompt" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="oklch(0.7 0.16 280)" stopOpacity={0.6} />
                    <stop offset="100%" stopColor="oklch(0.7 0.16 280)" stopOpacity={0} />
                  </linearGradient>
                  <linearGradient id="g-comp" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="oklch(0.75 0.18 200)" stopOpacity={0.6} />
                    <stop offset="100%" stopColor="oklch(0.75 0.18 200)" stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid stroke="rgba(127,127,127,0.15)" strokeDasharray="3 3" />
                <XAxis dataKey="ts" tickFormatter={(v) => new Date(v * 1000).getHours() + "h"} stroke="#888" fontSize={11} />
                <YAxis tickFormatter={fmtNumber} stroke="#888" fontSize={11} />
                <Tooltip
                  contentStyle={{ background: "rgba(20,20,30,0.95)", border: "1px solid #333", borderRadius: 8 }}
                  labelFormatter={(v) => new Date((v as number) * 1000).toLocaleString()}
                  formatter={(v) => fmtNumber(Number(v ?? 0))}
                />
                <Area type="monotone" dataKey="prompt_tokens" stroke="oklch(0.7 0.16 280)" fill="url(#g-prompt)" name="prompt" />
                <Area type="monotone" dataKey="completion_tokens" stroke="oklch(0.75 0.18 200)" fill="url(#g-comp)" name="completion" />
              </AreaChart>
            </ResponsiveContainer>
          </div>
        </Card>

        <CacheBreakdownCard rows={cache.data?.rows ?? []} loading={cache.isLoading} />
      </div>
    </div>
  );
}

// Cache behavior per catalog provider × family: hit ratio with honest
// denominators (prompt includes cached tokens), cache-write volume, and the
// USD the upstream prompt cache saved versus full input price.
function CacheBreakdownCard({ rows, loading }: { rows: CacheStatsRow[]; loading: boolean }) {
  const withData = rows.filter((r) => r.prompt_tokens > 0 || r.cached_tokens > 0);
  const totalSavings = rows.reduce((a, r) => a + r.cache_savings_usd, 0);
  const totalCached = rows.reduce((a, r) => a + r.cached_tokens, 0);
  const totalWrite = rows.reduce((a, r) => a + r.cache_write_tokens, 0);
  const totalPrompt = rows.reduce((a, r) => a + r.prompt_tokens, 0);

  if (loading) {
    return (
      <Card>
        <CardHeader title="Cache by provider × family" description="Loading…" />
      </Card>
    );
  }
  if (withData.length === 0) {
    return (
      <Card>
        <CardHeader title="Cache by provider × family" description="No cache observations yet" />
        <p className="text-xs text-neutral-500">
          Ratios appear once requests report upstream cache fields
          (Anthropic cache_read, OpenAI cached_tokens, Gemini cachedContent).
        </p>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader
        title="Cache by provider × family"
        description={
          totalPrompt > 0
            ? `${formatRatio(totalCached / totalPrompt)} overall hit · ${fmtUSD(totalSavings)} saved`
            : "upstream prompt cache"
        }
      />
      <div className="space-y-3 max-h-72 overflow-auto scroll-thin">
        {withData.slice(0, 8).map((r) => (
          <div key={`${r.catalog_provider}/${r.family}`} className="space-y-1">
            <div className="flex items-center justify-between gap-2 text-xs">
              <span className="font-mono truncate">
                {r.catalog_provider || "?"}
                <span className="text-neutral-400">/{r.family}</span>
              </span>
              {r.price_source === "reference" && (
                <span
                  className="shrink-0 text-[9px] px-1 py-0.5 rounded bg-amber-500/10 text-amber-700 dark:text-amber-400 border border-amber-500/20"
                  title="Catalog provider is unpriced (subscription plan); savings use the consensus price of this model across other providers"
                >
                  ref
                </span>
              )}
              <span className="tabular-nums font-semibold shrink-0">{formatRatio(r.hit_ratio)}</span>
            </div>
            <div className="h-1.5 rounded-full bg-neutral-100 dark:bg-neutral-800 overflow-hidden">
              <div
                className="h-full rounded-full"
                style={{ width: `${Math.min(100, r.hit_ratio * 100)}%`, background: "oklch(0.62 0.20 295)" }}
              />
            </div>
            <div className="flex items-center gap-2 text-[10px] text-neutral-500 tabular-nums">
              <span title="cached / prompt tokens">
                {fmtNumber(r.cached_tokens)} / {fmtNumber(r.prompt_tokens)} tok
              </span>
              {r.cache_write_tokens > 0 && (
                <span title="cache write tokens" className="text-fuchsia-600 dark:text-fuchsia-400">
                  +{fmtNumber(r.cache_write_tokens)}w
                </span>
              )}
              {r.cache_savings_usd > 0 && (
                <span className="inline-flex items-center gap-0.5 text-emerald-600 dark:text-emerald-400" title="saved vs full input price">
                  <ArrowDownRight className="size-3" />
                  {fmtUSD(r.cache_savings_usd)}
                </span>
              )}
              <span className="ml-auto">{fmtNumber(r.requests)} req</span>
            </div>
          </div>
        ))}
      </div>
      {totalWrite > 0 && (
        <p className="mt-3 pt-3 border-t border-neutral-200/70 dark:border-neutral-800/70 text-[10px] text-neutral-500">
          {fmtNumber(totalWrite)} tokens written into caches (write premium already in cost).
        </p>
      )}
    </Card>
  );
}

function KPIRow({ stats }: { stats?: Stats }) {
  const items = [
    { label: "Requests", value: fmtNumber(stats?.total_requests ?? 0), icon: Gauge, hue: "oklch(0.7 0.18 280)" },
    { label: "Prompt tokens", value: fmtNumber(stats?.total_prompt_tokens ?? 0), icon: Cpu, hue: "oklch(0.7 0.18 200)" },
    { label: "Completion tokens", value: fmtNumber(stats?.total_completion_tokens ?? 0), icon: Zap, hue: "oklch(0.75 0.18 140)" },
    { label: "Cost (USD)", value: fmtUSD(stats?.total_cost_usd ?? 0), icon: Coins, hue: "oklch(0.78 0.16 80)" },
    {
      label: "Upstream cache",
      value: ratio(stats?.total_cached_tokens, stats?.total_prompt_tokens),
      icon: Database,
      hue: "oklch(0.7 0.18 320)",
    },
    { label: "P95 latency", value: `${Math.round(stats?.p95_latency_ms ?? 0)} ms`, icon: Timer, hue: "oklch(0.7 0.18 20)" },
  ];
  return (
    <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 xl:grid-cols-7 gap-4">
      {items.map((it) => (
        <Card key={it.label} className="!p-4">
          <div className="flex items-center gap-2 text-[11px] uppercase tracking-wider text-neutral-500">
            <it.icon className="size-3.5" style={{ color: it.hue }} />
            {it.label}
          </div>
          <div className="mt-2 text-2xl font-semibold tabular-nums tracking-tight">{it.value}</div>
        </Card>
      ))}
    </div>
  );
}

function ratio(hits?: number, total?: number): string {
  if (!total) return "0%";
  return `${((hits ?? 0) / total * 100).toFixed(1)}%`;
}