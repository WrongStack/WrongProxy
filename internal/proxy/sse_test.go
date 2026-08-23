package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// mockOpenAIServer returns an httptest.Server that pretends to be api.openai.com.
//
//	POST /v1/chat/completions with stream:true  → SSE chunks + usage in final event
//	POST /v1/chat/completions with stream:false → JSON + usage
//
// It always returns 200 — the bug under regression is that the proxy used to
// return 401 (or some other broken status) for stream:true.
func mockOpenAIServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			for _, c := range []string{"Hello", ", ", "world", "!"} {
				evt := map[string]any{
					"object":  "chat.completion.chunk",
					"model":   req.Model,
					"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": c}}},
				}
				b, _ := json.Marshal(evt)
				_, _ = w.Write([]byte("data: "))
				_, _ = w.Write(b)
				_, _ = w.Write([]byte("\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
			final := map[string]any{
				"object":  "chat.completion.chunk",
				"model":   req.Model,
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 17, "completion_tokens": 4, "total_tokens": 21},
			}
			b, _ := json.Marshal(final)
			_, _ = w.Write([]byte("data: "))
			_, _ = w.Write(b)
			_, _ = w.Write([]byte("\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "chat.completion",
			"model":  req.Model,
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "Hello, world!"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 17, "completion_tokens": 4, "total_tokens": 21},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestHandler(t *testing.T, upstream string) *Handler {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	compat := map[string]Compat{
		"openai": {Name: "openai", BaseURL: upstream, Key: "sk-test"},
	}
	h := NewHandler(store, compat)
	// Test upstreams intentionally run on loopback HTTP; production uses the
	// SSRF-safe HTTPS transport configured by NewHandler.
	h.Client = &http.Client{}
	return h
}

func TestServeProxy_ForwardsClientAuthorizationWithoutConfiguredKey(t *testing.T) {
	var gotAuthorization, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthorization = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	t.Cleanup(upstream.Close)

	h := newTestHandler(t, upstream.URL)
	h.Compat["openai"] = Compat{Name: "openai", BaseURL: upstream.URL}
	req := httptest.NewRequest(http.MethodPost, "/proxy/api.openai.com/v1/chat/completions", strings.NewReader(`{"model":"test"}`))
	req.Header.Set("Authorization", "Client supplied authorization")
	rec := httptest.NewRecorder()
	h.ServeProxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotAuthorization != "Client supplied authorization" {
		t.Errorf("upstream Authorization = %q, want client header", gotAuthorization)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("upstream path = %q, want /v1/chat/completions", gotPath)
	}
}

func TestServeProxy_BlocksLoopbackTarget(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	h := NewHandler(store, nil)
	rec := httptest.NewRecorder()
	h.ServeProxy(rec, httptest.NewRequest(http.MethodGet, "/proxy/127.0.0.1:443/internal", nil))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "127.0.0.1") || strings.Contains(body, "non-public") {
		t.Errorf("response leaked blocked target details: %q", body)
	}
}

func readBody(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(b)
}

// TestSSE_UncachedReturnsUpstreamStatus is the regression test for the
// bug "stream:true returns 401 instead of upstream status". Before the fix
// the proxy either lost the upstream status or corrupted the stream body
// so client-side parsers reported a 401.
func TestSSE_UncachedReturnsUpstreamStatus(t *testing.T) {
	srv := mockOpenAIServer(t)
	h := newTestHandler(t, srv.URL)

	body := `{"model":"mock-gpt-4o-mini","stream":true,"messages":[{"role":"user","content":"hello"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/proxy/api.openai.com/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeProxy(rec, req)

	res := rec.Result()
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (regression: stream:true used to return 401)", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if res.Header.Get("X-Wrongproxy-Provider") != "openai-compatible" {
		t.Errorf("provider = %q, want openai-compatible", res.Header.Get("X-Wrongproxy-Provider"))
	}
	bodyOut := readBody(t, res)
	if !strings.Contains(bodyOut, "data: ") {
		t.Errorf("response body missing SSE framing: %q", bodyOut[:min(len(bodyOut), 120)])
	}
	if !strings.Contains(bodyOut, "[DONE]") {
		t.Errorf("response body missing [DONE] terminator")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
