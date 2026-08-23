// Package server wires the HTTP routes for WrongProxy.
package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/ersinkoc/wrongproxy/internal/proxy"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// ModelRefresher synchronizes the models.dev catalog on demand.
type ModelRefresher interface {
	Refresh(context.Context) error
}

// New returns a fully-configured *http.ServeMux for WrongProxy.
func New(store *storage.Store, ph *proxy.Handler, pricer ModelRefresher, webuiDir string) http.Handler {
	mux := http.NewServeMux()

	// Proxy entry point
	mux.Handle("/proxy/", ph)

	// Dashboard JSON API
	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, r *http.Request) {
		st, err := store.ComputeStats(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, st)
	})
	mux.HandleFunc("GET /api/providers", func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.ListProviderLabels(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if rows == nil {
			rows = []storage.ProviderLabel{}
		}
		writeJSON(w, map[string]any{"providers": rows})
	})
	mux.HandleFunc("GET /api/requests", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := atoiOr(q.Get("limit"), 100)
		offset := atoiOr(q.Get("offset"), 0)
		provider := q.Get("provider")
		model := q.Get("model")
		rows, err := store.ListRequests(r.Context(), limit, offset, provider, model)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if rows == nil {
			rows = []storage.Request{}
		}
		writeJSON(w, map[string]any{"requests": rows, "limit": limit, "offset": offset})
	})
	mux.HandleFunc("GET /api/requests/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		req, err := store.GetRequest(r.Context(), id)
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		evs, _ := store.ListEvents(r.Context(), id)
		if evs == nil {
			evs = []storage.Event{}
		}
		writeJSON(w, map[string]any{"request": req, "events": evs})
	})
	mux.HandleFunc("POST /api/models/sync", func(w http.ResponseWriter, r *http.Request) {
		if pricer == nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "pricing sync unavailable"})
			return
		}
		err := pricer.Refresh(r.Context())
		st, statusErr := store.LoadSyncStatus(r.Context())
		if statusErr != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": statusErr.Error()})
			return
		}
		if err != nil {
			writeJSONStatus(w, http.StatusBadGateway, map[string]any{"sync_status": st, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]any{"sync_status": st})
	})
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.ListModels(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if rows == nil {
			rows = []storage.Model{}
		}
		// sync_status surfaces the outcome of the most recent models.dev
		// attempt. Boot state (zero last_attempt) is treated as "never tried";
		// failed attempts keep last_error non-empty so the UI can render a
		// banner. Missing-price counts let the UI separate priced vs. unpriced
		// models without scanning the rows client-side.
		st, _ := store.LoadSyncStatus(r.Context())
		if st == nil {
			st = &storage.SyncStatus{}
		}
		writeJSON(w, map[string]any{
			"models":      rows,
			"sync_status": st,
		})
	})
	mux.HandleFunc("GET /api/timeseries", func(w http.ResponseWriter, r *http.Request) {
		hours := atoiOr(r.URL.Query().Get("hours"), 24)
		rows, err := store.Timeseries(r.Context(), hours)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if rows == nil {
			rows = []storage.TimeseriesBucket{}
		}
		writeJSON(w, map[string]any{"buckets": rows})
	})
	mux.HandleFunc("GET /api/cache", func(w http.ResponseWriter, r *http.Request) {
		hours := atoiOr(r.URL.Query().Get("hours"), 0)
		rows, err := store.ComputeCacheStats(r.Context(), hours)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if rows == nil {
			rows = []storage.CacheStatsRow{}
		}
		writeJSON(w, map[string]any{"rows": rows, "hours": hours})
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true})
	})

	// Static webui (SPA fallback). Registered last so /proxy/ + /api/* match first.
	if webuiDir != "" {
		mux.Handle("/", spa(webuiDir))
	}
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	writeJSONStatus(w, http.StatusOK, v)
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// spa serves a single-page-app: every unmatched path returns index.html.
func spa(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" {
			http.ServeFile(w, r, dir+"/index.html")
			return
		}
		// Try the file first; if not found, serve index.html for client routes.
		f, err := http.Dir(dir).Open(p[1:])
		if err != nil {
			http.ServeFile(w, r, dir+"/index.html")
			return
		}
		_ = f.Close()
		fs.ServeHTTP(w, r)
	})
}

// helpers used by handlers
func atoiOr(s string, def int) int {
	if s == "" {
		return def
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	return n
}