# WrongProxy

A transparent reverse proxy for AI model APIs. Point your client at WrongProxy instead of the provider, and it records every request — tokens, cost, prompt-cache behavior, tool calls — while serving a structured viewer and a live dashboard.

- **Zero configuration** — runs on `:8000` out of the box, keeps state in `~/.wrongproxy/`, requires no `.env`, and holds no provider credentials. (Optional: override the port with `-port` or `PORT`.) Client `Authorization` headers are forwarded verbatim.
- **models.dev catalog** — request URLs are matched against synced provider base URLs to resolve provider / model / family, even for relays and coding-plan endpoints.
- **Provider-faithful cache metrics** — upstream prompt-cache hits (OpenAI `cached_tokens`, Anthropic `cache_read`/`cache_creation`, Gemini `cachedContent`) are normalized into comparable hit ratios and USD savings.
- **Structured request viewer** — message timeline, tool definitions/calls/results, reasoning blocks and parameters rendered as UI, not raw JSON dumps. Wire shape (OpenAI / Anthropic / Gemini) is detected per request, including Anthropic-shaped relays behind generic routing.
- **SSRF-safe transparent routing** — public HTTPS destinations are resolved and validated at dial time; loopback, private, link-local, metadata and other IANA special-purpose ranges are rejected.

## Installation

Requires Go ≥ 1.23 and Node.js (for the web UI).

```bash
# build backend + webui, then run
make run

# or the plain binary (webui bundle served if webui/dist exists)
make build && ./bin/wrongproxy

# parallel dev mode: go run + vite
make dev
```

A `dev.sh` wrapper is also available: `./dev.sh start | stop | restart | status`.

### Port configuration

The listen port defaults to `:8000` and can be overridden two ways:

```bash
./bin/wrongproxy -port 9000   # flag wins over the environment
PORT=9000 ./bin/wrongproxy    # environment variable
```

Precedence: `-port` > `PORT` > `8000`. Invalid values (non-numeric, out of the 1–65535 range) fail loudly at startup instead of silently falling back to another port.

Docker: `make docker` / `make up` / `make down`.

## Architecture

```
client ──▶ :8000/proxy/<host>/<path...> ──▶ internal/proxy (detect route, stream, capture)
                        │
                        ├── internal/capture    usage extraction (plain + SSE, all wire shapes)
                        ├── internal/catalog    models.dev URL/model/family resolution + backfill
                        ├── internal/pricing    models.dev sync + provider-faithful cost math
                        ├── internal/storage    SQLite (~/.wrongproxy/wrongproxy.db)
                        └── internal/server     JSON API + embedded webui
                                                    webui/  React 19 + Vite + Tailwind v4
```

| Package | Responsibility |
|---|---|
| `cmd/wrongproxy` | entry point: server, sync loop, catalog snapshot + backfill wiring |
| `internal/proxy` | transparent routing, streaming-aware capture (bounded SSE ring buffer) |
| `internal/capture` | shape-agnostic usage extraction; normalization contract |
| `internal/catalog` | URL→provider matching, model resolution, historical backfill |
| `internal/pricing` | models.dev hourly sync, array/object pricing formats |
| `internal/storage` | SQLite store, idempotent migrations, cache aggregates |
| `internal/server` | REST API + webui hosting |
| `webui` | Dashboard, Requests, RequestDetail (structured viewer), Models |

## The `/proxy` URL scheme

Requests are addressed by upstream host in the path:

```
http://localhost:8000/proxy/api.openai.com/v1/chat/completions
http://localhost:8000/proxy/api.anthropic.com/v1/messages
http://localhost:8000/proxy/generativelanguage.googleapis.com/v1beta/models/gemini-2.0:generateContent
http://localhost:8000/proxy/api.z.ai/api/coding/paas/v4/chat/completions
http://localhost:8000/proxy/<any-public-https-host>/<path...>   → openai-compatible passthrough
```

Send the same body, headers and query you would send upstream. The response (including SSE streams) is passed through untouched while being observed.

## models.dev matching

models.dev exposes **base** URLs (`https://api.z.ai/paas/v4`); proxied requests carry **full** URLs. Matching is therefore host-exact + longest-path-prefix, never substring:

- `api.z.ai/paas/v4/chat/completions` → `zai-coding-plan` (prefix `/paas/v4` wins over the bare host entry)
- canonical providers (`api.openai.com`, `api.anthropic.com`, `generativelanguage.googleapis.com`) are hard-coded because their catalog entries ship no `api` field

Model resolution (per provider slice) is exact-only by design — an honest miss beats a wrong attribution:

1. exact key match (`provider/model`)
2. aggregator segment (`openai/gpt-4o` under `openrouter`)
3. trailing `-YYYYMMDD` stamps, request-side and catalog-side (shortest dated key wins)
4. cross-provider fallback: if the provider's own slice doesn't list the model (e.g. a relay serving `gpt-5.6-terra`), the curated family is taken from the providers that do list the same exact key

Rows captured before a feature landed are repaired by an idempotent **backfill** on startup and after each sync — including re-extracting usage from stored response bodies.

## Cache metrics

Upstream prompt-cache reporting is provider-specific, so captured usage is normalized to one contract:

```
prompt_tokens = uncached + cache_read + cache_write
hit_ratio     = cache_read / prompt_tokens
```

- **OpenAI**: `usage.prompt_tokens_details.cached_tokens` → cache read
- **Anthropic**: `usage.cache_read_input_tokens` / `cache_creation_input_tokens` (bare int or TTL-object forms)
- **Gemini**: `cachedContentTokenCount`

Savings are computed per provider family pricing: `cached × (input − cache_read) + writes × cache_write`. When the serving provider is a subscription plan with no published prices (e.g. coding-plan endpoints), savings use the **consensus price** of the same model across other providers; such rows are flagged `price_source: "reference"` (amber `ref` badge in the UI). Models priced nowhere report honest zeros — pricing is never invented.

## Web UI

- **Dashboard** — traffic, cost, cache-hit donut, "Cache by provider × family" breakdown with ratios, savings and reference flags
- **Requests** — live list with per-row cache pills; provider filter is catalog-aware (`minimax`, `zai-coding-plan`, …)
- **Request detail** — structured viewer: conversation timeline, tool definitions/calls/results paired up, reasoning blocks, parameter chips, wire-shape badge; `Raw` toggle for the original JSON/SSE
- **Models** — synced catalog with pricing, context sizes and missing-price visibility

## API

| Endpoint | Description |
|---|---|
| `GET /api/health` | liveness |
| `GET /api/stats` | totals, per-provider counts, latency percentiles |
| `GET /api/timeseries?hours=` | bucketed traffic |
| `GET /api/cache?hours=` | provider × family cache aggregates, hit ratio, savings, price source |
| `GET /api/providers` | distinct provider labels seen in history (filter options) |
| `GET /api/requests?limit=&offset=&provider=&model=` | request rows; provider filter matches the displayed identity |
| `GET /api/requests/{id}` | full row incl. bodies + events |
| `GET /api/models` | synced catalog + sync status |
| `POST /api/models/sync` | manual models.dev refresh |

## Development

```bash
make test                # Go test suite
make test-webui          # vitest + typecheck
make test-dev-lifecycle  # dev.sh lifecycle checks
```

CI (`.github/workflows/dev-lifecycle.yml`) runs the lifecycle matrix on `ubuntu-latest` and `macos-latest`.

State lives in `~/.wrongproxy/` (SQLite + logs). The database is git-ignored: it contains request bodies. WrongProxy never stores or manages provider API keys.

## License

[MIT](LICENSE) © WrongStack
