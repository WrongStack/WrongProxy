# Changelog

All notable changes to WrongProxy are documented in this file.

## [0.1.1] - 2026-08-26

### Added

- Configurable listen port: `-port` flag and `PORT` environment variable (precedence flag > env > default `:8000`). Invalid values (non-numeric, outside 1–65535) fail loudly at startup.

## [0.1.0] - 2026-08-23

### Added

- Zero-configuration startup: WrongProxy runs on `:8000`, requires no `.env`, flags, or server-held provider credentials, and keeps state in `~/.wrongproxy/`.
- Models.dev pricing synchronization with support for array and object pricing formats, catalog counts, missing-price visibility, and durable sync status.
- Manual catalog refresh through `POST /api/models/sync` and the **Refresh now** action on the Models page.
- Server endpoint coverage for manual refresh success and failure responses, including preservation of the last usable catalog after an upstream failure.
- SSRF-safe transparent routing: public HTTPS destinations are resolved and validated at dial time, then dialed directly to prevent DNS rebinding.
- Legacy SQLite migration that removes retired response-cache schema objects while retaining request history.
- Models.dev catalog matching: proxied URLs are matched against provider base URLs (host-exact + longest path prefix), resolving provider, model and family — including aggregator keys, date-stamped variants, and a cross-provider fallback for relays serving models their own catalog slice doesn't list. Captured rows are enriched at request time and repaired by an idempotent backfill on startup and after each sync.
- Provider-faithful prompt-cache tracking: OpenAI `cached_tokens`, Anthropic `cache_read_input_tokens` / `cache_creation_input_tokens` (bare-int and TTL-object forms) and Gemini `cachedContent` are normalized into a comparable hit ratio and USD savings (`GET /api/cache`). Subscription-plan providers without published prices fall back to the consensus price of the same model across other providers, flagged `price_source: "reference"`.
- Structured request viewer: conversation timeline, tool definitions/calls/results paired with their responses, reasoning blocks, parameter chips, and per-request wire-shape detection (OpenAI / Anthropic / Gemini, including Anthropic-shaped relays behind generic routing). Raw JSON/SSE toggle retained.
- Catalog-aware provider filter on the Requests page: `GET /api/providers` exposes the distinct displayed identities (e.g. `minimax`, `zai-coding-plan`) with counts; the filter matches the displayed identity rather than the routing provider.
- README (installation, architecture, `/proxy` URL scheme, models.dev matching, cache metrics) and MIT LICENSE.

### Changed

- Client-supplied authorization headers are forwarded to upstream providers; WrongProxy no longer reads, injects, or manages provider API keys.
- The dashboard reports upstream prompt-cache observations rather than maintaining a local response cache.
- Models sync failures are explicit in the API and Models page instead of silently presenting stale or zero-priced data.

### Security

- Blocks loopback, private, link-local, metadata, CGNAT, documentation, benchmarking, reserved, and other IANA special-purpose non-global address ranges.
- Rejects mixed safe/unsafe DNS responses and non-HTTPS proxy destinations.
- Returns generic upstream errors without leaking target resolution or dial details.

[0.1.1]: https://github.com/WrongStack/WrongProxy/releases/tag/v0.1.1
[0.1.0]: https://github.com/WrongStack/WrongProxy/releases/tag/v0.1.0
