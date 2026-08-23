# WrongProxy

> Transparent reverse proxy for AI APIs with a built-in observability dashboard.
> One Go binary + a React 19 SPA. Watch every request, every token, every dollar.

```
┌──────────┐    /proxy/api.openai.com/v1/chat/completions    ┌─────────────┐    https://api.openai.com     ┌──────────┐
│  Client  │ ──────────────────────────────────────────────▶ │ WrongProxy  │ ────────────────────────────▶ │  OpenAI  │
└──────────┘                                                 │  :8000      │ ◀──────── SSE / JSON ─────────└──────────┘
     ▲                                                       │             │
     │   stream                                               │  SQLite     │
     └────────────────────────────────────────────────────── │  + Web UI   │
                                                              └─────────────┘
```

## ✨ Features

- **Zero-config routing.** Point your client at `/proxy/<host>/<path>` and WrongProxy forwards it transparently. It does not own, inject, or require upstream credentials.
- **Streaming capture.** Full SSE / chunked passthrough with byte-level tee into SQLite, so you can replay requests later.
- **Token & cost tracking.** Parses `usage` blocks from each provider; falls back to a fast heuristic (`chars/4`). Cost comes from a synced `models.dev` price table.
- **Tool-call inspector.** Extracts OpenAI / Anthropic tool calls and renders them in the UI.
- **Dashboard.** KPIs (requests, tokens, cost, upstream cache ratio, p95 latency), 24h token-throughput area chart, provider pie chart, sortable request table, per-request detail view, models.dev-synced model catalog.
- **Modern stack.** Go 1.23 (no CGO — `modernc.org/sqlite`), React 19 + Vite 5 + Tailwind v4 (`@theme` + OKLCH) + Radix UI primitives + TanStack Query + Recharts.

## 🚀 Quick start

### 1. Run — no configuration required

WrongProxy needs no proxy API key, `.env` file, flags, or configuration. It always listens on `http://localhost:8000` and persists its database and log under `~/.wrongproxy/`. Client-supplied authorization headers pass through to the target upstream unchanged; server-held provider credentials and custom upstream overrides are intentionally unsupported.

### 2. Build & run (Make)

```bash
make run
```

This builds the React UI, then starts WrongProxy on `:8000`. Open <http://localhost:8000>.

### 3. Build & run (manual)

```bash
# Backend
go build -o bin/wrongproxy ./cmd/wrongproxy

# Frontend
cd webui && pnpm install && pnpm build && cd ..

# Run
./bin/wrongproxy
```

### 4. Docker

```bash
make docker   # build image
make up       # docker compose up
```

## 🔌 Proxy URLs

WrongProxy exposes the proxy under `/proxy/<host>/<rest>`. Examples:

| Provider            | Upstream URL                                             | WrongProxy URL                                                  |
| ------------------- | -------------------------------------------------------- | --------------------------------------------------------------- |
| OpenAI              | `https://api.openai.com/v1/chat/completions`             | `http://localhost:8000/proxy/api.openai.com/v1/chat/completions` |
| Anthropic           | `https://api.anthropic.com/v1/messages`                  | `http://localhost:8000/proxy/api.anthropic.com/v1/messages`     |
| Gemini              | `https://generativelanguage.googleapis.com/v1beta/...`   | `http://localhost:8000/proxy/generativelanguage.googleapis.com/v1beta/models/...` |
| OpenAI-compatible   | `https://api.z.ai/paas/v4/chat/completions`              | `http://localhost:8000/proxy/api.z.ai/paas/v4/chat/completions` |

## 🧪 curl tests

Each request supplies its own upstream authorization; WrongProxy never requires, injects, or configures provider API keys. Request and response bodies are captured for the dashboard, so do not send sensitive payload content you do not want retained in `~/.wrongproxy/wrongproxy.db`.

```bash
# OpenAI streaming
curl -N http://localhost:8000/proxy/api.openai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <your-upstream-key>" \
  -d '{
    "model": "gpt-4o-mini",
    "messages": [{"role":"user","content":"Say hi in 5 words"}],
    "stream": true
  }'

# Anthropic
curl -N http://localhost:8000/proxy/api.anthropic.com/v1/messages \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <your-upstream-key>" \
  -H "anthropic-version: 2023-06-01" \
  -d '{
    "model": "claude-3-5-sonnet-latest",
    "max_tokens": 256,
    "messages": [{"role":"user","content":"Hello"}]
  }'

# OpenAI-compatible (Zhipu / z.ai)
curl -N http://localhost:8000/proxy/api.z.ai/paas/v4/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <your-upstream-key>" \
  -d '{"model":"glm-4.5","messages":[{"role":"user","content":"hi"}]}'
```

The response headers include WrongProxy metadata:

```
X-WrongProxy-Request-Id: <uuid>
X-WrongProxy-Provider:   openai | anthropic | gemini | openai-compatible
```

## ⚙️ Fixed local behavior

There is no runtime configuration. WrongProxy listens on `:8000`, serves a built UI from `./webui/dist` when present, syncs pricing hourly, and stores `wrongproxy.db` plus `wrongproxy.log` in `~/.wrongproxy/`. Docker uses a named volume mounted at the container user's `~/.wrongproxy/` for the same persistent state. Proxy destinations are limited to publicly routable HTTPS endpoints.

## 📊 Dashboard routes (JSON API)

| Endpoint                   | Returns                                         |
| -------------------------- | ----------------------------------------------- |
| `GET /api/stats`           | Aggregated KPIs (totals, latency, upstream cached-token totals) |
| `GET /api/requests`        | Recent requests (`?limit=`, `?offset=`, filters)|
| `GET /api/requests/{id}`   | Single request + event timeline                 |
| `GET /api/models`          | Synced model catalog and sync status from models.dev |
| `POST /api/models/sync`    | Immediately refresh the models.dev catalog      |
| `GET /api/timeseries`      | Hourly buckets (`?hours=24`)                    |
| `GET /api/health`          | `{"ok": true}`                                  |

## 🗂️ Project layout

```
.
├── cmd/wrongproxy/main.go        # Entry point, server wiring
├── internal/
│   ├── proxy/                    # Detector, upstream streaming, handler
│   ├── capture/                  # Token counting, SSE event parsing
│   ├── storage/                  # SQLite + queries + migrations
│   ├── pricing/                  # models.dev sync + cost calc
│   ├── server/                   # HTTP mux + JSON API + SPA serving
│   └── config/                   # fixed local state path
├── webui/                        # React 19 + Vite + Tailwind v4 SPA
│   └── src/
│       ├── pages/                # Dashboard, Requests, RequestDetail, Models
│       ├── components/{ui,layout,charts}
│       └── lib/                  # api, format helpers
├── Dockerfile
├── docker-compose.yml
└── Makefile
```

## 🧱 Architecture notes

- **Pure-Go SQLite** (`modernc.org/sqlite`) — no CGO dependency, single binary.
- **Provider detection** derives the upstream from the URL host. The proxy forwards public HTTPS targets while preserving client request headers—including authorization. DNS results are validated and dialed directly, so private, loopback, link-local, and metadata addresses cannot be reached through the proxy.
- **Streaming** is byte-for-byte passthrough via `http.Flusher`, with a parallel `countingReader` tee that accumulates the response for token/cost extraction.
- **Pricing** syncs from `https://models.dev/api.json` every hour; the first sync happens on startup. Unknown models return $0 cost rather than erroring.

## 🛠️ Make targets

```bash
make help         # list targets
make build        # build backend + frontend
make run          # build then run
make dev          # parallel dev mode (go run + vite)
make docker       # build Docker image
make up           # docker compose up
make down         # docker compose down
make test         # go tests + webui full build (tsc -b + vite)
make clean        # remove build artifacts
```

## 🧪 Verifying the dashboard

### Runtime smoke

```bash
# Start the proxy in one shell — no proxy configuration is needed.
./bin/wrongproxy &

# One request — passthrough (the proxy never caches; every call goes upstream)
curl -N -X POST http://localhost:8000/proxy/api.openai.com/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <your-upstream-key>' \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}' \
  -D /tmp/h1.txt -o /tmp/b1.txt
grep -iE 'HTTP/|X-WrongProxy' /tmp/h1.txt

# Verify the dashboard row + cost
# (cached_tokens = tokens the upstream provider served from ITS prompt cache —
#  Anthropic cache_read / OpenAI cached_tokens / Gemini cachedContent. WrongProxy
#  itself never caches; every request goes upstream.)
curl -s 'http://localhost:8000/api/requests?limit=5' | jq '.requests[] | {status, model, prompt_tokens, completion_tokens, cached_tokens, cost_usd, latency_ms}'
curl -s http://localhost:8000/api/stats | jq '.total_cost_usd'
```

### Browser visual smoke

1. Open <http://localhost:8000/> in your browser — the dashboard shell renders dark, with the six KPI cards and the 24-hour token area chart.
2. Open <http://localhost:8000/requests> — the **Latency distribution** histogram appears as soon as a row exists; a "no price" amber badge appears on rows whose model wasn't priced by models.dev.
3. Open <http://localhost:8000/models> — the **SyncBanner** sits at the top. Once models.dev syncs, you'll see "Synced N priced models" in emerald and, if any rows lack pricing, a "Missing price" section below with the unpriced rows.

### Mock upstream for offline smoke

If you don't have a real provider key handy, you can smoke-test the proxy against a mock. Save this as `mock_openai.go` and run it on `:19001`:

```go
// mock_openai.go — minimal OpenAI-compatible upstream for proxy smoke testing.
// POST /v1/chat/completions responds with a fixed usage block (prompt=17, comp=4).
// stream:true returns SSE chunks (data: {...}\n\n) ending with [DONE].
// stream:false returns a single JSON completion.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

var counter atomic.Int64

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		n := counter.Add(1)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			for _, c := range []string{"Hello", ", ", "world", "!"} {
				evt := map[string]any{
					"object":  "chat.completion.chunk",
					"model":   req.Model,
					"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": c}}},
				}
				b, _ := json.Marshal(evt)
				fmt.Fprintf(w, "data: %s\n\n", b)
				if f, ok := w.(http.Flusher); ok { f.Flush() }
			}
			final := map[string]any{
				"object": "chat.completion.chunk", "model": req.Model,
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
				"usage": map[string]any{"prompt_tokens": 17, "completion_tokens": 4, "total_tokens": 21},
			}
			b, _ := json.Marshal(final)
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
			if f, ok := w.(http.Flusher); ok { f.Flush() }
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": fmt.Sprintf("chatcmpl-%d", n), "object": "chat.completion",
			"created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0,
				"message":      map[string]any{"role": "assistant", "content": "Hello, world!"},
				"finish_reason": "stop"}},
			"usage": map[string]any{"prompt_tokens": 17, "completion_tokens": 4, "total_tokens": 21},
		})
	})
	fmt.Println("mock_openai listening on :19001")
	_ = http.ListenAndServe(":19001", mux)
}
```

The automated proxy tests use an in-process mock upstream, so no runtime override or configuration is needed:

```bash
go test ./internal/proxy
```

### Cleaning sentetik test data

If you've been running the proxy against a mock or manually injected rows into the database for testing, you can reset it to a clean state without losing the schema:

```bash
# Stop the proxy, then:
sqlite3 ~/.wrongproxy/wrongproxy.db "DELETE FROM models; UPDATE sync_status SET last_success=0, last_attempt=0, last_error='', models_total=0, models_with_price=0, models_missing_price=0 WHERE id=1;"
# Or, to start fully fresh:
rm ~/.wrongproxy/wrongproxy.db ~/.wrongproxy/wrongproxy.db-wal ~/.wrongproxy/wrongproxy.db-shm
./bin/wrongproxy  # re-creates the schema on next startup
```

After cleanup, restart the proxy; the first models.dev sync starts immediately.

## 🤖 Recommended coding agent — WrongStack

WrongProxy lives in the same ecosystem as **[WrongStack](https://github.com/wrongstack/wrongstack)** — a free, open-source (MIT) AI coding agent built from scratch: it reads code, edits files, runs commands, and verifies its work across six surfaces (terminal REPL, full-screen TUI, browser WebUI, SimpleUI, Desktop, and the cross-machine HQ command center) — with every tool call behind an explicit permission boundary.

If you want an AI agent hacking on this repo (or your own), WrongStack is our one and only recommendation:

```bash
npm i -g wrongstack && wrongstack
```

Why it fits right next to WrongProxy:

| Capability                       | What you get                                                                                          |
| -------------------------------- | ----------------------------------------------------------------------------------------------------- |
| 🧠 **Memory that lasts**         | Project-wide SAGE long-term memory — decisions, conventions, and root causes persist across sessions   |
| 🤖 **A fleet, not a lone agent** | 77-role roster with Director orchestration, isolated budgets, and one shared inter-agent mailbox       |
| 🔌 **~140 providers, zero lock-in** | Catalog synced live from [models.dev](https://models.dev) — the same source WrongProxy uses for pricing |
| 🗂️ **Real work tracking**        | Durable Kanban boards with dependencies and atomic verification gates                                  |
| 🦂 **Auto code review**          | Chimera review agents critique your diffs with severity-ranked findings and one-line fixes             |
| 🔐 **Locked down by default**    | Permission policy on every tool call; project-root containment that YOLO mode can't override           |

> WrongStack is not a wrapper around another coding CLI — it's a complete agent written top to bottom: its own compact kernel, its own provider transports, 61 built-in tools, and a multi-agent runtime that boots fully offline. Free, open source, MIT.

## 📝 License

WrongProxy is released under the **MIT License** — free for personal **and** commercial use.

You are free to:

- ✅ Use, copy, modify, merge, publish, and distribute the software
- ✅ Use it commercially and integrate it into your own products
- ✅ Keep your modifications private (no obligation to open-source them)

The only condition:

- 📋 The copyright notice and permission notice must be included in all copies or substantial portions of the software.

The software is provided **"as is"**, without warranty of any kind — see the full text below.

<details>
<summary>📄 Full MIT License text</summary>

```text
MIT License

Copyright (c) 2026 WrongProxy contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

</details>