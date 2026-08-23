import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BarChart, Bar, XAxis, YAxis, Tooltip, ResponsiveContainer, CartesianGrid, Legend } from "recharts";
import { api, type ModelRow, type SyncStatus } from "@/lib/api";
import { fmtNumber } from "@/lib/format";
import { Card } from "@/components/ui/card";
import { Database, RefreshCw, AlertCircle, AlertTriangle, CheckCircle2 } from "lucide-react";

const providerHue: Record<string, string> = {
  openai: "oklch(0.7 0.18 165)",
  anthropic: "oklch(0.7 0.18 60)",
  gemini: "oklch(0.7 0.18 240)",
  "openai-compatible": "oklch(0.7 0.18 290)",
  zhipu: "oklch(0.7 0.18 20)",
  groq: "oklch(0.7 0.18 130)",
  mistral: "oklch(0.7 0.18 320)",
};

// Build a per-provider cost comparison dataset: average $/M input and output
// across all models of that provider. Empty providers are skipped so the
// chart only shows real data — never zeros invented from absence.
function buildCostChartData(models: ModelRow[]) {
  const buckets = new Map<string, { in: number[]; out: number[] }>();
  for (const m of models) {
    if (!m.cost_input && !m.cost_output) continue;
    let b = buckets.get(m.provider);
    if (!b) {
      b = { in: [], out: [] };
      buckets.set(m.provider, b);
    }
    if (m.cost_input) b.in.push(m.cost_input);
    if (m.cost_output) b.out.push(m.cost_output);
  }
  const avg = (xs: number[]) => (xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : 0);
  return Array.from(buckets.entries())
    .map(([provider, v]) => ({
      provider,
      input: Number(avg(v.in).toFixed(3)),
      output: Number(avg(v.out).toFixed(3)),
    }))
    .sort((a, b) => b.input + b.output - (a.input + a.output));
}

export function Models() {
  const queryClient = useQueryClient();
  const q = useQuery({ queryKey: ["models"], queryFn: api.models, refetchInterval: 60_000 });
  const refresh = useMutation({
    mutationFn: api.refreshModels,
    onSettled: async () => {
      await queryClient.invalidateQueries({ queryKey: ["models"] });
    },
  });

  const allModels = q.data?.models ?? [];
  const syncStatus: SyncStatus | undefined = q.data?.sync_status;

  // group by provider
  const grouped: Record<string, ModelRow[]> = {};
  for (const m of allModels) {
    (grouped[m.provider] ??= []).push(m);
  }
  const providers = Object.keys(grouped).sort();

  // Missing-price rows — surfaced separately so they don't silently return $0
  // in cost computation. The Models page now makes this explicit.
  const missingPriceModels = allModels.filter((m) => !m.has_price);

  return (
    <div className="space-y-6">
      <header className="flex items-end justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Models</h1>
          <p className="text-sm text-neutral-500 dark:text-neutral-400">
            Synced from <a className="text-brand-600 dark:text-brand-300 hover:underline" href="https://models.dev" target="_blank" rel="noreferrer">models.dev</a> on startup and every hour.
          </p>
        </div>
        <div className="flex items-center gap-3">
          <div className="text-xs text-neutral-500 inline-flex items-center gap-2">
            <Database className="size-3.5" /> {allModels.length} models
          </div>
          <button
            type="button"
            onClick={() => refresh.mutate()}
            disabled={refresh.isPending}
            className="inline-flex min-h-11 items-center gap-2 rounded-md border border-neutral-200 px-3 text-xs font-medium text-neutral-700 transition-colors hover:bg-neutral-100 disabled:cursor-wait disabled:opacity-60 dark:border-neutral-700 dark:text-neutral-200 dark:hover:bg-neutral-800"
          >
            <RefreshCw className={`size-3.5 ${refresh.isPending ? "animate-spin" : ""}`} />
            {refresh.isPending ? "Refreshing…" : "Refresh now"}
          </button>
        </div>
      </header>

      {refresh.isError && (
        <div role="alert" className="flex items-start gap-2 rounded-md border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-700 dark:text-rose-300">
          <AlertCircle className="size-4 shrink-0" />
          <span>Refresh failed: {refresh.error.message}. The previous catalog is still available.</span>
        </div>
      )}

      <SyncBanner status={syncStatus} loading={q.isLoading} />

      {(() => {
        const chartData = buildCostChartData(allModels);
        if (chartData.length === 0) return null;
        return (
          <Card>
            <div className="flex items-end justify-between mb-3">
              <div>
                <h3 className="text-sm font-semibold tracking-tight">Provider cost comparison</h3>
                <p className="text-xs text-neutral-500 mt-0.5">
                  Average $/M tokens across all synced models, per provider.
                </p>
              </div>
              <span className="text-[11px] text-neutral-500">
                {chartData.length} providers
              </span>
            </div>
            <div className="h-64">
              <ResponsiveContainer>
                <BarChart data={chartData} margin={{ top: 5, right: 12, bottom: 0, left: 0 }}>
                  <CartesianGrid stroke="rgba(127,127,127,0.15)" strokeDasharray="3 3" vertical={false} />
                  <XAxis dataKey="provider" stroke="#888" fontSize={11} />
                  <YAxis stroke="#888" fontSize={11} tickFormatter={(v) => `${v}`} />
                  <Tooltip
                    contentStyle={{ background: "rgba(20,20,30,0.95)", border: "1px solid #333", borderRadius: 8 }}
                    cursor={{ fill: "rgba(127,127,127,0.08)" }}
                    formatter={(v) => `${Number(v ?? 0).toFixed(3)}`}
                  />
                  <Legend wrapperStyle={{ fontSize: 11 }} />
                  <Bar dataKey="input"  name="input $/M"  fill="oklch(0.7 0.18 240)" radius={[3, 3, 0, 0]} />
                  <Bar dataKey="output" name="output $/M" fill="oklch(0.7 0.18 60)"  radius={[3, 3, 0, 0]} />
                </BarChart>
              </ResponsiveContainer>
            </div>
          </Card>
        );
      })()}

      {providers.length === 0 && !q.isLoading && (
        <Card>
          <p className="text-sm text-neutral-500">
            No model pricing yet. The first <span className="kbd">models.dev</span> sync happens on startup; if you're offline,
            restart once online or run <span className="kbd">curl https://models.dev/api.json</span> to verify connectivity.
          </p>
        </Card>
      )}

      {missingPriceModels.length > 0 && (
        <Card>
          <div className="flex items-end justify-between mb-3">
            <div>
              <h3 className="text-sm font-semibold tracking-tight flex items-center gap-2">
                <AlertTriangle className="size-4 text-amber-500" />
                Missing price
                <span className="text-[11px] font-normal text-neutral-500">
                  {missingPriceModels.length} of {allModels.length} models
                </span>
              </h3>
              <p className="text-xs text-neutral-500 mt-0.5">
                These rows are surfaced because their token costs would silently return $0 in cost totals.
              </p>
            </div>
          </div>
          <div className="overflow-x-auto scroll-thin">
            <table className="w-full text-sm">
              <thead className="text-[11px] uppercase tracking-wider text-neutral-500">
                <tr>
                  <th className="text-left py-2">Provider</th>
                  <th className="text-left py-2">Model</th>
                  <th className="text-right py-2">Context</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-neutral-100 dark:divide-neutral-800">
                {missingPriceModels.map((m) => (
                  <tr key={m.id}>
                    <td className="py-1.5">
                      <span className="inline-flex items-center gap-2">
                        <span className="size-2 rounded-full" style={{ background: providerHue[m.provider] ?? "#888" }} />
                        <span className="text-neutral-600 dark:text-neutral-400">{m.provider}</span>
                      </span>
                    </td>
                    <td className="py-1.5 font-mono text-xs">{m.model}</td>
                    <td className="py-1.5 text-right tabular-nums text-neutral-500">
                      {m.context_tokens ? fmtNumber(m.context_tokens) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      {providers.map((p) => (
        <Card key={p}>
          <h2 className="text-sm font-semibold mb-3 flex items-center gap-2">
            <span className="size-2.5 rounded-full" style={{ background: providerHue[p] ?? "#888" }} />
            {p}
            <span className="ml-2 text-[11px] text-neutral-500">{grouped[p].length} models</span>
          </h2>
          <div className="overflow-x-auto scroll-thin">
            <table className="w-full text-sm">
              <thead className="text-[11px] uppercase tracking-wider text-neutral-500">
                <tr>
                  <th className="text-left py-2">Model</th>
                  <th className="text-right py-2">Input $/M</th>
                  <th className="text-right py-2">Output $/M</th>
                  <th className="text-right py-2">Cache read</th>
                  <th className="text-right py-2">Cache write</th>
                  <th className="text-right py-2">Context</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-neutral-100 dark:divide-neutral-800">
                {grouped[p].map((m) => (
                  <tr key={m.id} className={m.has_price ? "" : "opacity-60"}>
                    <td className="py-2 font-mono text-xs">
                      <span className="inline-flex items-center gap-2">
                        {m.model}
                        {!m.has_price && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/10 text-amber-700 dark:text-amber-400">
                            no price
                          </span>
                        )}
                      </span>
                    </td>
                    <td className="py-2 text-right tabular-nums">${m.cost_input.toFixed(3)}</td>
                    <td className="py-2 text-right tabular-nums">${m.cost_output.toFixed(3)}</td>
                    <td className="py-2 text-right tabular-nums text-neutral-500">
                      {m.cost_cache_read ? `${m.cost_cache_read.toFixed(3)}` : "—"}
                    </td>
                    <td className="py-2 text-right tabular-nums text-neutral-500">
                      {m.cost_cache_write ? `${m.cost_cache_write.toFixed(3)}` : "—"}
                    </td>
                    <td className="py-2 text-right tabular-nums text-neutral-500">
                      {m.context_tokens ? fmtNumber(m.context_tokens) : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      ))}
    </div>
  );
}

// SyncBanner surfaces the outcome of the most recent models.dev attempt.
// States: never-tried, syncing, success-with-counts, failed-with-error.
// Designed to be skimmable: a glance at the colour tells the operator whether
// the dashboard's cost numbers can be trusted.
function SyncBanner({ status, loading }: { status: SyncStatus | undefined; loading: boolean }) {
  if (loading) {
    return (
      <div className="flex items-center gap-2 text-xs text-neutral-500 px-1">
        <RefreshCw className="size-3.5 animate-spin" />
        <span>Loading models.dev sync status…</span>
      </div>
    );
  }
  if (!status || (status.last_attempt === 0 && status.last_success === 0)) {
    return (
      <Card>
        <div className="flex items-center gap-3 text-sm text-neutral-500">
          <RefreshCw className="size-4 animate-spin-slow text-neutral-400" />
          <div>
            <div className="font-medium text-neutral-700 dark:text-neutral-300">Sync not yet attempted</div>
            <div className="text-xs">
              The first <span className="kbd">models.dev</span> sync runs on startup and every hour thereafter.
            </div>
          </div>
        </div>
      </Card>
    );
  }
  if (status.last_error) {
    // A non-empty error is authoritative: timestamp precision is seconds, so
    // a success and a failed retry can occur within the same second.
    return (
      <Card>
        <div className="flex items-start gap-3">
          <AlertCircle className="size-5 text-rose-500 shrink-0 mt-0.5" />
          <div className="min-w-0 flex-1">
            <div className="font-medium text-rose-700 dark:text-rose-400">models.dev sync failed</div>
            <div className="mt-1 text-xs text-neutral-600 dark:text-neutral-400 font-mono break-all">
              {status.last_error}
            </div>
            <div className="mt-2 text-[11px] text-neutral-500">
              Last attempt: {new Date(status.last_attempt * 1000).toLocaleString()}
              {status.last_success > 0 && (
                <> · last success: {new Date(status.last_success * 1000).toLocaleString()}</>
              )}
            </div>
          </div>
        </div>
      </Card>
    );
  }
  // Most recent attempt succeeded.
  return (
    <Card>
      <div className="flex items-start gap-3">
        <CheckCircle2 className="size-5 text-emerald-500 shrink-0 mt-0.5" />
        <div className="min-w-0 flex-1">
          <div className="font-medium text-emerald-700 dark:text-emerald-400">
            Synced {status.models_with_price} priced models
            {status.models_missing_price > 0 && (
              <span className="ml-2 text-amber-700 dark:text-amber-400 inline-flex items-center gap-1">
                <AlertTriangle className="size-3.5" />
                {status.models_missing_price} missing price
              </span>
            )}
          </div>
          <div className="mt-1 text-[11px] text-neutral-500">
            Last sync: {new Date(status.last_success * 1000).toLocaleString()} ·
            {" "}{status.models_total} total ·{" "}
            {status.models_with_price} priced ·{" "}
            {status.models_missing_price} missing-price
          </div>
        </div>
      </div>
    </Card>
  );
}