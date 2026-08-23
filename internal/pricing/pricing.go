// Package pricing syncs model pricing data from models.dev and computes cost.
//
// models.dev exposes a public JSON document of all known providers and models
// along with their per-million-token USD prices. We fetch it on a schedule and
// cache it in SQLite; cost lookups fall back to 0 when a model is unknown.
package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ersinkoc/wrongproxy/internal/capture"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

// models.dev /api.json is shaped as a top-level map of provider id → provider
// object (no "providers" wrapper). Each provider object has a "models" map
// keyed by model id.
//
// The "cost" field is **heterogeneous across providers**: some emit
//
//	[input, output, cache_read, cache_write]  (a 2- or 4-element array)
//
// and others emit an object
//
//	{"input": 1.5, "output": 6.0, "cache_read": 0.3, "cache_write": 3.0}.
//
// We store it as RawMessage and dispatch at the call site so a single
// schema variant doesn't fail the whole sync.
//
// "limit" is an object like {"context": 200000, "output": 8192}; we keep it
// as RawMessage too and decode just the fields we currently use, so a
// future schema addition surfaces as a parse warning rather than a hard
// failure.
type modelsDevProvider struct {
	// API is the provider's base URL ("https://api.z.ai/paas/v4"); empty for
	// canonical providers that models.dev leaves without an api field.
	API    string          `json:"api"`
	Name   string          `json:"name"`
	Models map[string]struct {
		Cost    json.RawMessage `json:"cost"`
		Limit   json.RawMessage `json:"limit"`
		Family  string          `json:"family"`
	} `json:"models"`
}

// costFields extracts input/output/cache_read/cache_write from a cost value
// that may be either a 2- or 4-element array or a map. Missing slots and
// explicit JSON nulls default to zero; a malformed variant of one shape falls
// through to the other rather than zeroing the whole entry. The
// cost-per-million-tokens USD convention matches models.dev's API.
type costFields struct {
	Input, Output, CacheRead, CacheWrite float64
}

func parseCost(raw json.RawMessage) costFields {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return costFields{}
	}
	// Array form: [input, output, cache_read?, cache_write?]. Elements are
	// pointers so heterogeneous arrays like [0.15, 0.6, null, 0.3] decode
	// with the null slot (→ nil) instead of failing the whole array.
	if raw[0] == '[' {
		var arr []*float64
		if err := json.Unmarshal(raw, &arr); err == nil {
			get := func(i int) float64 {
				if i < len(arr) && arr[i] != nil {
					return *arr[i]
				}
				return 0
			}
			return costFields{Input: get(0), Output: get(1), CacheRead: get(2), CacheWrite: get(3)}
		}
	}
	// Object form: {"input":..., "output":..., "cache_read":..., "cache_write":...}.
	var obj map[string]*float64
	if err := json.Unmarshal(raw, &obj); err == nil {
		get := func(k string) float64 {
			if v := obj[k]; v != nil {
				return *v
			}
			return 0
		}
		return costFields{Input: get("input"), Output: get("output"), CacheRead: get("cache_read"), CacheWrite: get("cache_write")}
	}
	return costFields{}
}

// Pricer computes USD cost from token usage against the synced price table.
type Pricer struct {
	store  *storage.Store
	client *http.Client
	mu     sync.Mutex
}

// New returns a Pricer.
func New(store *storage.Store) *Pricer {
	return &Pricer{
		store:  store,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// SyncNow fetches models.dev and replaces the local table. Safe to call
// concurrently; SQLite writes are serialized.
func (p *Pricer) SyncNow(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://models.dev/api.json", nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("models.dev fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("models.dev status %d", resp.StatusCode)
	}
	var doc map[string]modelsDevProvider
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return fmt.Errorf("models.dev decode: %w", err)
	}

	var models []storage.Model
	var providers []storage.Provider
	for provName, prov := range doc {
		// Record every provider that exposes an api base URL; canonical hosts
		// (openai/anthropic/google) have no api field and are handled by the
		// catalog's canonicalHosts table instead.
		if strings.TrimSpace(prov.API) != "" {
			providers = append(providers, storage.Provider{
				ID: provName, Name: prov.Name, API: strings.TrimSpace(prov.API),
			})
		}
		for modelName, m := range prov.Models {
			// `cost` may be either an array [input, output, cache_read?, cache_write?]
			// or an object {input, output, cache_read, cache_write}; parseCost dispatches.
			c := parseCost(m.Cost)
			// `limit` is a small object (e.g. {"context": 200000}); decode
			// lazily so a future schema addition doesn't fail the whole sync —
			// but surface undecodable garbage instead of silently zeroing it.
			var limit struct {
				Context float64 `json:"context"`
			}
			if trimmed := bytes.TrimSpace(m.Limit); len(trimmed) > 0 && string(trimmed) != "null" {
				if err := json.Unmarshal(trimmed, &limit); err != nil {
					log.Printf("[pricing] %s/%s: undecodable limit %s: %v", provName, modelName, trimmed, err)
				}
			}
			// Record every model (even when models.dev supplied no price) so
			// the Models page can surface missing-price entries. UpsertModels
			// stamps has_price based on whether c.Input or c.Output is non-zero.
			models = append(models, storage.Model{
				ID:             provName + "/" + modelName,
				Provider:       provName,
				Model:          modelName,
				CostInput:      c.Input,
				CostOutput:     c.Output,
				CostCacheRead:  c.CacheRead,
				CostCacheWrite: c.CacheWrite,
				ContextTokens:  int(limit.Context),
				Family:         m.Family,
			})
		}
	}
	if len(models) == 0 {
		// Reset the model counts so the UI's SyncBanner shows "Synced 0 priced
		// models" + the failed-state last_error message rather than a stale
		// count from a prior successful sync that no longer reflects reality.
		if err := p.store.RecordSyncCounts(ctx, 0, 0, 0); err != nil {
			log.Printf("[pricing] reset counts after empty fetch failed: %v", err)
		}
		return fmt.Errorf("models.dev returned no models")
	}
	if err := p.store.UpsertProviders(ctx, providers); err != nil {
		return fmt.Errorf("upsert providers: %w", err)
	}
	return p.store.UpsertModels(ctx, models)
}

// SyncLoop runs SyncNow once immediately, then every interval. Returns when ctx is canceled.
//
// Each attempt stamps last_attempt + last_error in sync_status so the Models
// page can surface failures instead of silently returning $0. Successful
// runs stamp last_success and clear last_error; model counts are written by
// UpsertModels → RecordSyncCounts.
func (p *Pricer) SyncLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	p.runOnce(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.runOnce(ctx)
		}
	}
}

// Refresh synchronizes pricing immediately and records the resulting status.
// Existing catalog rows remain available if the upstream fetch fails.
func (p *Pricer) Refresh(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Stamp the attempt before performing network I/O without clearing a prior
	// failure. A successful sync must still have a LastAttempt value; otherwise
	// a later failure in the same second can be indistinguishable from success.
	if err := p.store.RecordSyncStarted(ctx); err != nil {
		log.Printf("[pricing] record sync start failed: %v", err)
	}
	if err := p.SyncNow(ctx); err != nil {
		_ = p.store.RecordSyncAttempt(ctx, err.Error())
		log.Printf("[pricing] sync failed: %v", err)
		return err
	}
	if err := p.store.RecordSyncSuccess(ctx); err != nil {
		log.Printf("[pricing] record success failed: %v", err)
		return err
	}
	log.Printf("[pricing] sync ok")
	return nil
}

// runOnce keeps the background loop best-effort; callers that need a result
// (such as the manual refresh API) use Refresh directly.
func (p *Pricer) runOnce(ctx context.Context) {
	_ = p.Refresh(ctx)
}

// costTableEntry is one priced model row, with provider context.
type costTableEntry struct {
	Model      storage.Model
	ProviderID string
}

// Cost returns USD for a given (provider, model, usage) tuple. Falls back to 0
// when the model is unknown; never errors so it can be used in hot paths.
//
// Cost math is provider-faithful:
//
//	uncached_in × input + cached × cache_read + cache_write × cache_write +
//	completion × output
//
// When cache_read is unpriced but input is priced, cached tokens are charged
// at the full input rate (models.dev convention: missing slot ⇒ same as
// input). When the catalog row carries no price at all, the result is $0 and
// the Models page surfaces the row as missing-price instead.
func (p *Pricer) Cost(ctx context.Context, provider, model string, u *capture.Usage) float64 {
	if u == nil || model == "" {
		return 0
	}
	models, err := p.store.ListModels(ctx)
	if err != nil {
		return 0
	}
	id := provider + "/" + strings.TrimPrefix(model, provider+"/")
	var best *costTableEntry
	for i := range models {
		row := models[i]
		if row.ID == id || row.Model == model {
			best = &costTableEntry{Model: row, ProviderID: row.Provider}
			break
		}
	}
	if best == nil {
		return 0
	}
	return CostFromUsage(&best.Model, u)
}

// CostFromUsage computes provider-faithful USD for a usage snapshot against
// one catalog price row. Exposed for backfill reuse.
func CostFromUsage(m *storage.Model, u *capture.Usage) float64 {
	if m == nil || u == nil {
		return 0
	}
	perM := func(v float64) float64 { return v / 1_000_000 }
	cached := u.CachedTokens
	if cached > u.PromptTokens {
		cached = u.PromptTokens
	}
	uncached := u.PromptTokens - cached
	if uncached < 0 {
		uncached = 0
	}
	cacheRead := m.CostCacheRead
	if cacheRead == 0 && m.CostInput > 0 {
		// Unpriced cache-read slot ⇒ charge input rate for cached tokens.
		cacheRead = m.CostInput
	}
	return perM(float64(uncached))*m.CostInput +
		perM(float64(cached))*cacheRead +
		perM(float64(u.CacheWriteTokens))*m.CostCacheWrite +
		perM(float64(u.CompletionTokens))*m.CostOutput
}

// CacheSavingsUSD returns how much the upstream prompt cache saved versus
// paying full input price for the cached tokens: cached × (input − cache_read)
// per million. A negative savings (cache_read priced above input — not seen in
// practice) is clamped to 0 at the call site if the UI prefers.
func CacheSavingsUSD(m *storage.Model, u *capture.Usage) float64 {
	if m == nil || u == nil || u.CachedTokens <= 0 {
		return 0
	}
	saved := m.CostInput - m.CostCacheRead
	if saved <= 0 {
		return 0
	}
	return float64(u.CachedTokens) / 1_000_000 * saved
}
