# Changelog

All notable changes to WrongProxy are documented in this file.

## [0.1.0] - 2026-08-23

### Added

- Zero-configuration startup: WrongProxy runs on `:8000`, requires no `.env`, flags, or server-held provider credentials, and keeps state in `~/.wrongproxy/`.
- Models.dev pricing synchronization with support for array and object pricing formats, catalog counts, missing-price visibility, and durable sync status.
- Manual catalog refresh through `POST /api/models/sync` and the **Refresh now** action on the Models page.
- Server endpoint coverage for manual refresh success and failure responses, including preservation of the last usable catalog after an upstream failure.
- SSRF-safe transparent routing: public HTTPS destinations are resolved and validated at dial time, then dialed directly to prevent DNS rebinding.
- Legacy SQLite migration that removes retired response-cache schema objects while retaining request history.

### Changed

- Client-supplied authorization headers are forwarded to upstream providers; WrongProxy no longer reads, injects, or manages provider API keys.
- The dashboard reports upstream prompt-cache observations rather than maintaining a local response cache.
- Models sync failures are explicit in the API and Models page instead of silently presenting stale or zero-priced data.

### Security

- Blocks loopback, private, link-local, metadata, CGNAT, documentation, benchmarking, reserved, and other IANA special-purpose non-global address ranges.
- Rejects mixed safe/unsafe DNS responses and non-HTTPS proxy destinations.
- Returns generic upstream errors without leaking target resolution or dial details.

[0.1.0]: https://github.com/ersinkoc/wrongproxy/releases/tag/v0.1.0
