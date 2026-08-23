package catalog

import (
	"context"
	"log"
	"strings"
	"sync/atomic"

	"github.com/ersinkoc/wrongproxy/internal/capture"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// Resolver is the runtime catalog matcher. It keeps an immutable Snapshot
// behind an atomic pointer: Load() rebuilds it from storage (after every
// models.dev sync), while request-time lookups take a consistent view with
// no locking.
type Resolver struct {
	store *storage.Store
	snap  atomic.Pointer[Snapshot]
}

// NewResolver builds a Resolver over the store and eagerly loads the first
// snapshot (empty when no sync has run yet — lookups then simply miss).
func NewResolver(store *storage.Store) *Resolver {
	r := &Resolver{store: store}
	_ = r.Load(context.Background())
	return r
}

// Load rebuilds the snapshot from the persisted providers/models tables.
// Called by main at boot and by the pricing sync loop callback after each
// successful sync. A load error keeps the previous snapshot and is returned
// (callers log and continue).
func (r *Resolver) Load(ctx context.Context) error {
	providers, err := r.store.ListProviders(ctx)
	if err != nil {
		return err
	}
	models, err := r.store.ListModels(ctx)
	if err != nil {
		return err
	}
	snap := NewSnapshot(toProviderInfos(providers), toModelInfos(models))
	r.snap.Store(snap)
	return nil
}

// Match implements proxy.CatalogResolver: full request URL → catalog provider.
func (r *Resolver) Match(host, path string) string {
	s := r.snap.Load()
	if s == nil {
		return ""
	}
	return s.MatchURL(host, path)
}

// Resolve implements proxy.CatalogResolver: model string → (catalog model
// key, family). family falls back to a name-derived value when models.dev
// omits it, so families group usefully even for unlisted models.
func (r *Resolver) Resolve(providerID, model string) (string, string, bool) {
	s := r.snap.Load()
	if s == nil {
		return "", "", false
	}
	m, ok := s.ResolveModel(providerID, model)
	if !ok {
		return "", "", false
	}
	return m.Model, FamilyFor(m), true
}

// Snapshot exposes the loaded snapshot for backfill and diagnostics.
func (r *Resolver) Snapshot() *Snapshot { return r.snap.Load() }

func toProviderInfos(rows []storage.Provider) []ProviderInfo {
	out := make([]ProviderInfo, 0, len(rows))
	for _, p := range rows {
		out = append(out, ProviderInfo{ID: p.ID, Name: p.Name, API: p.API})
	}
	return out
}

func toModelInfos(rows []storage.Model) []ModelInfo {
	out := make([]ModelInfo, 0, len(rows))
	for _, m := range rows {
		out = append(out, ModelInfo{ID: m.ID, Provider: m.Provider, Model: m.Model, Family: m.Family})
	}
	return out
}

// Backfill recomputes catalog enrichment for stored request rows that lack
// it (created before this feature, or captured while no catalog was synced).
// It also repairs rows whose model resolved only after a catalog update.
// Requests are processed in pages; each row is updated only when something
// actually changed, so a no-op backfill issues zero writes.
func (r *Resolver) Backfill(ctx context.Context, store *storage.Store) (int, error) {
	s := r.snap.Load()
	if s == nil {
		return 0, nil
	}
	updated := 0
	const pageSize = 500
	seen := map[string]bool{}
	for offset := 0; ; offset += pageSize {
		rows, err := store.ListRequests(ctx, pageSize, offset, "", "")
		if err != nil {
			return updated, err
		}
		if len(rows) == 0 {
			break
		}
		for i := range rows {
			row := rows[i]
			if seen[row.ID] {
				continue // ListRequests is ts-ordered; INSERT OR REPLACE can re-serve rows across pages
			}
			seen[row.ID] = true
			changed := false
			if row.CatalogProvider == "" || row.ModelFamily == "" {
				host, rest := splitProxyURL(row.Path)
				prov := s.MatchURL(host, rest)
				catModel, fam := "", ""
				if prov != "" {
					if m, ok := s.ResolveModel(prov, row.Model); ok {
						catModel, fam = m.Model, FamilyFor(m)
					}
				} else if row.Provider != "" {
					if m, ok := s.ResolveModel(row.Provider, row.Model); ok {
						catModel, fam = m.Model, FamilyFor(m)
					}
				}
				if prov != "" || catModel != "" {
					if prov != row.CatalogProvider || catModel != row.CatalogModel || fam != row.ModelFamily {
						row.CatalogProvider, row.CatalogModel, row.ModelFamily = prov, catModel, fam
						changed = true
					}
				}
			}
			// Usage repair: rows captured before shape-agnostic extraction
			// landed carry cached/write=0 even though the captured response
			// still holds the usage frames (SSE ring buffer). Re-extract and
			// take field-wise maxima; also recompute cost so ratios/savings
			// reflect what the upstream actually reported.
			if row.ResponseBody != "" && (row.CachedTokens == 0 || row.CacheWriteTokens == 0) {
				if u := capture.ExtractBestUsage(row.ResponseBody); u != nil {
					if u.CachedTokens > row.CachedTokens || u.CacheWriteTokens > row.CacheWriteTokens {
						row.CachedTokens = max64(row.CachedTokens, u.CachedTokens)
						row.CacheWriteTokens = max64(row.CacheWriteTokens, u.CacheWriteTokens)
						if u.PromptTokens > row.PromptTokens {
							row.PromptTokens = u.PromptTokens
						}
						if u.CompletionTokens > row.CompletionTokens {
							row.CompletionTokens = u.CompletionTokens
						}
						changed = true
					}
				}
			}
			if !changed {
				continue
			}
			if err := store.InsertRequest(ctx, &row); err != nil {
				log.Printf("[catalog] backfill %s: %v", row.ID, err)
				continue
			}
			updated++
		}
		if len(rows) < pageSize {
			break
		}
	}
	return updated, nil
}

// splitProxyURL mirrors proxy.splitHostPath without an import cycle.
func splitProxyURL(p string) (host, rest string) {
	s := strings.TrimPrefix(p, "/proxy/")
	s = strings.TrimPrefix(s, "/")
	if i := strings.Index(s, "/"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
