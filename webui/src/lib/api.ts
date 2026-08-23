export interface RequestRow {
  id: string;
  ts: number;
  method: string;
  path: string;
  provider: string;
  model: string;
  status: number;
  bytes_in: number;
  bytes_out: number;
  prompt_tokens: number;
  completion_tokens: number;
  cached_tokens: number;
  cost_usd: number;
  latency_ms: number;
  error?: string;
  // Catalog enrichment resolved from models.dev (empty when unmatched).
  catalog_provider?: string;
  catalog_model?: string;
  model_family?: string;
  // Anthropic-style cache write tokens (0 elsewhere).
  cache_write_tokens?: number;
}

export interface RequestEvent {
  id: number;
  request_id: string;
  ts: number;
  kind: string;
  data: string;
}

export interface RequestDetail {
  request: RequestRow & { request_body: string; response_body: string };
  events: RequestEvent[];
}

export interface Stats {
  total_requests: number;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  // total_cached_tokens is the sum of upstream-reported prompt cache hit
  // tokens (Anthropic cache_read, OpenAI cached_tokens, Gemini cachedContent).
  // The Dashboard renders a cache-hit ratio = total_cached_tokens / total_prompt_tokens.
  total_cached_tokens: number;
  total_cost_usd: number;
  avg_latency_ms: number;
  p95_latency_ms: number;
  requests_by_provider: Record<string, number>;
}

export interface TimeseriesBucket {
  ts: number;
  requests: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
}

export interface ModelRow {
  id: string;
  provider: string;
  model: string;
  cost_input: number;
  cost_output: number;
  cost_cache_read: number;
  cost_cache_write: number;
  context_tokens: number;
  // has_price is true when models.dev supplied at least one of input/output
  // pricing for this model. Rows with has_price=false are surfaced in the
  // Models page's "Missing price" section so they don't silently return $0.
  has_price: boolean;
}

export interface RefreshModelsResult {
  sync_status: SyncStatus;
  error?: string;
}

export interface SyncStatus {
  last_success: number;
  last_attempt: number;
  last_error: string;
  models_total: number;
  models_with_price: number;
  models_missing_price: number;
}

export interface CacheStatsRow {
  catalog_provider: string;
  family: string;
  requests: number;
  prompt_tokens: number;
  cached_tokens: number;
  cache_write_tokens: number;
  hit_ratio: number;
  cache_savings_usd: number;
  full_price_cost_usd: number;
  actual_cost_usd: number;
  avg_latency_ms: number;
  /** "reference" when the catalog provider is unpriced (subscription plan) and
   *  savings come from the consensus price of the same model elsewhere. */
  price_source?: string;
}

async function get<T>(url: string): Promise<T> {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`${url} → ${res.status}`);
  return res.json() as Promise<T>;
}

async function readError(res: Response): Promise<Error> {
  const body = (await res.json().catch(() => null)) as { error?: string } | null;
  return new Error(body?.error ?? `Request failed (${res.status})`);
}

export interface ProviderOption {
  label: string;
  count: number;
}

export const api = {
  stats: () => get<Stats>("/api/stats"),
  providers: () => get<{ providers: ProviderOption[] }>("/api/providers"),
  requests: (limit = 100, offset = 0, provider = "", model = "") =>
    get<{ requests: RequestRow[] }>(
      `/api/requests?limit=${limit}&offset=${offset}&provider=${provider}&model=${model}`
    ),
  request: (id: string) => get<RequestDetail>(`/api/requests/${id}`),
  models: () => get<{ models: ModelRow[]; sync_status: SyncStatus }>("/api/models"),
  refreshModels: async (): Promise<RefreshModelsResult> => {
    const res = await fetch("/api/models/sync", { method: "POST" });
    if (!res.ok) throw await readError(res);
    return (await res.json()) as RefreshModelsResult;
  },
  timeseries: (hours = 24) =>
    get<{ buckets: TimeseriesBucket[] }>(`/api/timeseries?hours=${hours}`),
  cacheStats: (hours = 0) =>
    get<{ rows: CacheStatsRow[]; hours: number }>(`/api/cache?hours=${hours}`),
};