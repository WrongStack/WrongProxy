package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ersinkoc/wrongproxy/internal/capture"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// Handler holds dependencies for proxy request execution.
type Handler struct {
	Store  *storage.Store
	Compat map[string]Compat
	Client *http.Client
	// CostFn computes USD for a request; set by main wiring.
	CostFn func(ctx context.Context, provider, model string, u *capture.Usage) float64
	// Resolver optionally enriches requests with catalog metadata (models.dev
	// provider/model/family). Nil ⇒ enrichment is skipped and rows are
	// backfilled later by the catalog sync job.
	Resolver CatalogResolver
}

// CatalogResolver resolves (routingProvider, urlHost, urlPath, modelString) to
// catalog metadata. Implemented by the catalog package's Resolver; defined
// here to avoid an import cycle (catalog imports storage, proxy imports both).
type CatalogResolver interface {
	// Match returns the catalog provider id for the request URL, or "".
	Match(host, path string) string
	// Resolve returns (catalog model key, family) for a model string, or ok=false.
	Resolve(providerID, model string) (modelKey string, family string, ok bool)
}

// NewHandler constructs a Handler with sensible defaults.
func NewHandler(store *storage.Store, compat map[string]Compat) *Handler {
	return &Handler{
		Store:  store,
		Compat: compat,
		Client: &http.Client{
			Timeout:   0, // streaming — let the upstream set its own
			Transport: newSafeTransport(lookupNetIP),
		},
	}
}

// ServeHTTP makes *Handler implement http.Handler (alias for ServeProxy).
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.ServeProxy(w, r)
}

// ServeProxy is the entry point for /proxy/<host>/<path> requests.
func (h *Handler) ServeProxy(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id := uuid.NewString()

	// proxyPath is whatever came in after /proxy/; Detect uses it for routing.
	proxyPath := strings.TrimPrefix(r.URL.Path, "/proxy/")
	route, ok := Detect(proxyPath, h.Compat)
	if !ok {
		http.Error(w, "unknown upstream host", http.StatusBadGateway)
		return
	}

	// Read body up-front so we can both forward and persist it.
	var reqBody []byte
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		reqBody = b
	}
	model := capture.ExtractModel(string(reqBody))
	promptEst := capture.EstimateTokens(string(reqBody))
	isStream := wantsStream(reqBody)

	// Build upstream request
	upstreamURL := route.BaseURL + "/" + proxyPath[strings.Index(proxyPath, "/")+1:]
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(reqBody))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	copyHeaders(upReq.Header, r.Header)
	upReq.Header.Del("Host")
	upReq.Header.Del("Content-Length")
	if route.Key != "" {
		upReq.Header.Set("Authorization", "Bearer "+route.Key)
	}

	// Capture must survive the client disconnecting right after the response
	// is written (curl, health probes): r.Context() is canceled the moment
	// the connection closes, which would silently drop the history row
	// (InsertRequest returns context.Canceled and the error is ignored).
	captureCtx := context.WithoutCancel(r.Context())

	upResp, err := h.Client.Do(upReq)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		_ = h.Store.InsertRequest(captureCtx, &storage.Request{
			ID: id, TS: start.Unix(), Method: r.Method, Path: r.URL.Path,
			Provider: string(route.Provider), Model: model, Status: http.StatusBadGateway,
			BytesIn: int64(len(reqBody)), Error: err.Error(),
		})
		return
	}
	defer upResp.Body.Close()

	upContentType := upResp.Header.Get("Content-Type")
	if upContentType == "" {
		upContentType = "application/json"
	}

	// Copy upstream headers, then stream body while recording.
	copyHeaders(w.Header(), upResp.Header)
	w.Header().Set("X-WrongProxy-Request-Id", id)
	w.Header().Set("X-WrongProxy-Provider", string(route.Provider))
	w.WriteHeader(upResp.StatusCode)

	flusher, _ := w.(http.Flusher)

	// Streaming-aware recorder: keeps a bounded ring of the most recent SSE
	// events so we can extract `usage` without buffering the entire response
	// in memory. For non-stream responses, captures the whole body.
	var captured string
	var bytesOut int64
	var usage *capture.Usage

	if isStream || strings.HasPrefix(strings.ToLower(upContentType), "text/event-stream") {
		// SSE / streaming path: stream bytes to the client as they arrive and
		// accumulate the last few events for usage extraction.
		var sseAccum strings.Builder
		sseAccum.Grow(8 * 1024)
		const sseRingLimit = 32 * 1024 // bound: last ~32 KB is plenty for usage extraction
		pending := make([]byte, 0, 4096)

		buf := make([]byte, 4096)
		for {
			n, rerr := upResp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				if flusher != nil {
					flusher.Flush()
				}
				bytesOut += int64(n)

				// Append to SSE ring buffer; when full, drop the front half.
				pending = append(pending, buf[:n]...)
				if len(pending) > sseRingLimit {
					pending = pending[len(pending)-sseRingLimit:]
				}
				sseAccum.Reset()
				sseAccum.Write(pending)
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				break
			}
		}
		captured = sseAccum.String()
		usage = extractUsage(route.Provider, captured)
	} else {
		// Non-stream path: capture the entire body (small, fits in memory).
		bodyBytes, _ := io.ReadAll(upResp.Body)
		_, _ = w.Write(bodyBytes)
		if flusher != nil {
			flusher.Flush()
		}
		captured = string(bodyBytes)
		bytesOut = int64(len(bodyBytes))
		usage = extractUsage(route.Provider, captured)
	}

	// Fall back to heuristic estimation when usage isn't reported. Wire shape
	// does not always follow the route (Anthropic-compatible relays behind
	// openai-compatible routing, aggregators mixing shapes), so the plain
	// route extractor's result is merged with a shape-agnostic best-effort
	// scan (plain + SSE, all providers) using field-wise maxima.
	completionEst := capture.EstimateTokens(captured)
	merged := capture.MergeUsage(
		capture.MaxMerge(usage, capture.ExtractBestUsage(captured)),
		promptEst,
		completionEst,
	)
	cost := 0.0
	if h.CostFn != nil {
		cost = h.CostFn(r.Context(), string(route.Provider), model, merged)
	}

	// Catalog enrichment: map the request URL to the models.dev provider and
	// resolve the model against that provider's catalog slice.
	catalogProvider, catalogModel, modelFamily := "", "", ""
	if h.Resolver != nil {
		host, rest := splitHostPath(r.URL.Path)
		catalogProvider = h.Resolver.Match(host, rest)
		if catalogProvider != "" {
			if mk, fam, ok := h.Resolver.Resolve(catalogProvider, model); ok {
				catalogModel, modelFamily = mk, fam
			}
		}
		// Routing-provider fallback: a compat relay may serve a model that
		// the URL didn't identify (aggregators). Try the route provider id
		// when URL matching came up empty.
		if catalogProvider == "" && model != "" {
			if mk, fam, ok := h.Resolver.Resolve(string(route.Provider), model); ok {
				catalogModel, modelFamily = mk, fam
			}
		}
	}

	_ = h.Store.InsertRequest(captureCtx, &storage.Request{
		ID:               id,
		TS:               start.Unix(),
		Method:           r.Method,
		Path:             r.URL.Path,
		Provider:         string(route.Provider),
		Model:            model,
		Status:           upResp.StatusCode,
		BytesIn:          int64(len(reqBody)),
		BytesOut:         bytesOut,
		PromptTokens:     merged.PromptTokens,
		CompletionTokens: merged.CompletionTokens,
		CachedTokens:     merged.CachedTokens,
		CacheWriteTokens: merged.CacheWriteTokens,
		CostUSD:          cost,
		LatencyMS:        time.Since(start).Milliseconds(),
		RequestBody:      truncate(string(reqBody), 200_000),
		ResponseBody:     truncate(captured, 500_000),
		CatalogProvider:  catalogProvider,
		CatalogModel:     catalogModel,
		ModelFamily:      modelFamily,
	})
}

// wantsStream reports whether the request body asks for SSE / streaming output.
func wantsStream(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &req)
	return req.Stream
}

func extractUsage(p Provider, body string) *capture.Usage {
	switch p {
	case ProviderOpenAI, ProviderCompat:
		return capture.ExtractOpenAIUsage(body)
	case ProviderAnthropic:
		return capture.ExtractAnthropicUsage(body)
	case ProviderGemini:
		return capture.ExtractGeminiUsage(body)
	}
	return nil
}

// splitHostPath turns "/proxy/<host>/<path…>" into (host, "/path…"). When the
// URL carries no path beyond the host, rest is "".
func splitHostPath(proxyURLPath string) (host, rest string) {
	s := strings.TrimPrefix(proxyURLPath, "/proxy/")
	s = strings.TrimPrefix(s, "/")
	if i := strings.Index(s, "/"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

func copyHeaders(dst, src http.Header) {
	for k, v := range src {
		for _, val := range v {
			dst.Add(k, val)
		}
	}
}

type countingReader struct {
	r     io.Reader
	bytes int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes += int64(n)
	return n, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "...[truncated]"
}
