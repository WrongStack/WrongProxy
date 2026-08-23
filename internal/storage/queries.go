package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Request is the persisted representation of one proxied API call.
type Request struct {
	ID               string  `json:"id"`
	TS               int64   `json:"ts"`
	Method           string  `json:"method"`
	Path             string  `json:"path"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Status           int     `json:"status"`
	BytesIn          int64   `json:"bytes_in"`
	BytesOut         int64   `json:"bytes_out"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	LatencyMS        int64   `json:"latency_ms"`
	Error            string  `json:"error,omitempty"`
	RequestBody      string  `json:"request_body,omitempty"`
	ResponseBody     string  `json:"response_body,omitempty"`
	// Catalog enrichment resolved from models.dev at capture/backfill time.
	// CatalogProvider is the models.dev provider id ("" when unmatched);
	// Provider above remains the routing provider as detected by the proxy.
	CatalogProvider  string `json:"catalog_provider,omitempty"`
	CatalogModel     string `json:"catalog_model,omitempty"`
	ModelFamily      string `json:"model_family,omitempty"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
}

// Event is a single SSE / lifecycle event tied to a request.
type Event struct {
	ID        int64  `json:"id"`
	RequestID string `json:"request_id"`
	TS        int64  `json:"ts"`
	Kind      string `json:"kind"`
	Data      string `json:"data"`
}

// Model is a pricing row synced from models.dev.
type Model struct {
	ID             string  `json:"id"`
	Provider       string  `json:"provider"`
	Model          string  `json:"model"`
	CostInput      float64 `json:"cost_input"`
	CostOutput     float64 `json:"cost_output"`
	CostCacheRead  float64 `json:"cost_cache_read"`
	CostCacheWrite float64 `json:"cost_cache_write"`
	ContextTokens  int     `json:"context_tokens"`
	UpdatedAt      int64   `json:"updated_at"`
	// HasPrice is true when models.dev supplied at least one of input/output
	// pricing for this model. Rows with HasPrice=false are surfaced separately
	// in the Models page so the user can see which entries are priced-only-by-
	// absence (and therefore contribute $0 silently to dashboard totals).
	HasPrice bool `json:"has_price"`
	// Family is the models.dev model family ("gpt", "claude-sonnet", …).
	// Empty when models.dev omits it; backfill/UI fall back to name-derived.
	Family string `json:"family"`
}

// Provider is one models.dev provider entry (id, display name, base API URL).
type Provider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	API       string `json:"api"`
	UpdatedAt int64  `json:"updated_at"`
}

// InsertRequest persists a captured request.
func (s *Store) InsertRequest(ctx context.Context, r *Request) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT OR REPLACE INTO requests (
			id, ts, method, path, provider, model, status,
			bytes_in, bytes_out, prompt_tokens, completion_tokens,
			cached_tokens, cost_usd, latency_ms, error,
			request_body, response_body,
			catalog_provider, catalog_model, model_family, cache_write_tokens
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		r.ID, r.TS, r.Method, r.Path, r.Provider, r.Model, r.Status,
		r.BytesIn, r.BytesOut, r.PromptTokens, r.CompletionTokens,
		r.CachedTokens, r.CostUSD, r.LatencyMS, r.Error,
		r.RequestBody, r.ResponseBody,
		r.CatalogProvider, r.CatalogModel, r.ModelFamily, r.CacheWriteTokens,
	)
	return err
}

// AppendEvent stores a streamed event.
func (s *Store) AppendEvent(ctx context.Context, e *Event) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO request_events (request_id, ts, kind, data) VALUES (?, ?, ?, ?)`,
		e.RequestID, e.TS, e.Kind, e.Data,
	)
	return err
}

// ListRequests returns the most recent requests with optional filtering.
//
// The provider filter matches the *displayed* identity: catalog_provider
// when the URL resolved against models.dev, else the routing provider. This
// is what the Requests page label shows, so filtering by "minimax" returns
// rows labeled minimax even though their routing provider is
// openai-compatible.
func (s *Store) ListRequests(ctx context.Context, limit, offset int, provider, model string) ([]Request, error) {
	q := `SELECT id, ts, method, path, provider, model, status, bytes_in, bytes_out,
	             prompt_tokens, completion_tokens, cached_tokens, cost_usd, latency_ms,
	             error, request_body, response_body,
	             catalog_provider, catalog_model, model_family, cache_write_tokens
	      FROM requests WHERE 1=1`
	args := []any{}
	if provider != "" {
		q += " AND COALESCE(NULLIF(catalog_provider, ''), provider) = ?"
		args = append(args, provider)
	}
	if model != "" {
		q += " AND model = ?"
		args = append(args, model)
	}
	q += " ORDER BY ts DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		if err := rows.Scan(&r.ID, &r.TS, &r.Method, &r.Path, &r.Provider, &r.Model, &r.Status,
			&r.BytesIn, &r.BytesOut, &r.PromptTokens, &r.CompletionTokens,
			&r.CachedTokens, &r.CostUSD, &r.LatencyMS, &r.Error,
			&r.RequestBody, &r.ResponseBody,
			&r.CatalogProvider, &r.CatalogModel, &r.ModelFamily, &r.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ProviderLabel is one filterable provider entry: the displayed identity
// (catalog_provider, else routing provider) plus its request count.
type ProviderLabel struct {
	Label string `json:"label"`
	Count int64  `json:"count"`
}

// ListProviderLabels returns the distinct displayed provider identities
// seen in request history, most frequent first. Feeds the Requests page
// provider filter so catalog providers (minimax, zai-coding-plan) are
// filterable, not just the four routing providers.
func (s *Store) ListProviderLabels(ctx context.Context) ([]ProviderLabel, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(catalog_provider, ''), provider) AS label, COUNT(*)
		FROM requests
		WHERE model != ''
		GROUP BY label
		ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderLabel
	for rows.Next() {
		var p ProviderLabel
		if err := rows.Scan(&p.Label, &p.Count); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetRequest fetches a single request by id.
func (s *Store) GetRequest(ctx context.Context, id string) (*Request, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id, ts, method, path, provider, model, status,
		bytes_in, bytes_out, prompt_tokens, completion_tokens, cached_tokens,
		cost_usd, latency_ms, error, request_body, response_body,
		catalog_provider, catalog_model, model_family, cache_write_tokens
		FROM requests WHERE id = ?`, id)
	var r Request
	if err := row.Scan(&r.ID, &r.TS, &r.Method, &r.Path, &r.Provider, &r.Model, &r.Status,
		&r.BytesIn, &r.BytesOut, &r.PromptTokens, &r.CompletionTokens,
		&r.CachedTokens, &r.CostUSD, &r.LatencyMS, &r.Error,
		&r.RequestBody, &r.ResponseBody,
		&r.CatalogProvider, &r.CatalogModel, &r.ModelFamily, &r.CacheWriteTokens); err != nil {
		return nil, err
	}
	return &r, nil
}

// ListEvents fetches all events for a request, in order.
func (s *Store) ListEvents(ctx context.Context, requestID string) ([]Event, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, request_id, ts, kind, data FROM request_events
		 WHERE request_id = ? ORDER BY id ASC`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.RequestID, &e.TS, &e.Kind, &e.Data); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UpsertModels replaces the models table with the supplied models.
// has_price is set per-row based on whether models.dev supplied any pricing;
// missing-price rows are still recorded (so the Models page can surface them)
// but excluded from cost computation in pricing.Cost.
func (s *Store) UpsertModels(ctx context.Context, models []Model) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM models`); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO models
		(id, provider, model, cost_input, cost_output, cost_cache_read, cost_cache_write, context_tokens, updated_at, has_price, family)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	now := time.Now().Unix()
	withPrice, missingPrice := 0, 0
	for _, m := range models {
		hasPrice := 0
		if m.CostInput > 0 || m.CostOutput > 0 {
			hasPrice = 1
			withPrice++
		} else {
			missingPrice++
		}
		if _, err := stmt.ExecContext(ctx, m.ID, m.Provider, m.Model,
			m.CostInput, m.CostOutput, m.CostCacheRead, m.CostCacheWrite,
			m.ContextTokens, now, hasPrice, m.Family); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Persist sync counters so the dashboard can show what the last sync saw.
	return s.RecordSyncCounts(ctx, len(models), withPrice, missingPrice)
}

// UpsertProviders replaces the providers table with the supplied rows.
func (s *Store) UpsertProviders(ctx context.Context, providers []Provider) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM providers`); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO providers (id, name, api, updated_at)
		VALUES (?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	now := time.Now().Unix()
	for _, p := range providers {
		if _, err := stmt.ExecContext(ctx, p.ID, p.Name, p.API, now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// ListProviders returns all synced provider entries.
func (s *Store) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, name, api, updated_at FROM providers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.ID, &p.Name, &p.API, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecordSyncCounts updates the model-count breakdown after a successful sync.
// Called automatically by UpsertModels; exposed for tests.
func (s *Store) RecordSyncCounts(ctx context.Context, total, withPrice, missingPrice int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sync_status SET
		models_total = ?, models_with_price = ?, models_missing_price = ? WHERE id = 1`,
		total, withPrice, missingPrice)
	return err
}

// ListModels returns all known models.
func (s *Store) ListModels(ctx context.Context) ([]Model, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, provider, model, cost_input, cost_output, cost_cache_read, cost_cache_write, context_tokens, updated_at, has_price, family
		 FROM models ORDER BY provider, model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Model
	for rows.Next() {
		var m Model
		var hasPrice int
		if err := rows.Scan(&m.ID, &m.Provider, &m.Model, &m.CostInput, &m.CostOutput,
			&m.CostCacheRead, &m.CostCacheWrite, &m.ContextTokens, &m.UpdatedAt, &hasPrice, &m.Family); err != nil {
			return nil, err
		}
		m.HasPrice = hasPrice != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// SyncStatus surfaces the state of the most recent models.dev sync to the UI.
// last_success/last_attempt are Unix seconds; last_error is "" when the most
// recent attempt succeeded (or no attempt has happened yet).
type SyncStatus struct {
	LastSuccess        int64  `json:"last_success"`
	LastAttempt        int64  `json:"last_attempt"`
	LastError          string `json:"last_error"`
	ModelsTotal        int    `json:"models_total"`
	ModelsWithPrice    int    `json:"models_with_price"`
	ModelsMissingPrice int    `json:"models_missing_price"`
}

// LoadSyncStatus returns the current sync_status row. Returns the zero-value
// (not an error) when no sync has run yet — this is the boot state.
func (s *Store) LoadSyncStatus(ctx context.Context) (*SyncStatus, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT last_success, last_attempt, last_error,
		models_total, models_with_price, models_missing_price FROM sync_status WHERE id = 1`)
	var st SyncStatus
	if err := row.Scan(&st.LastSuccess, &st.LastAttempt, &st.LastError,
		&st.ModelsTotal, &st.ModelsWithPrice, &st.ModelsMissingPrice); err != nil {
		return nil, err
	}
	return &st, nil
}

// RecordSyncStarted stamps last_attempt before an upstream request while
// preserving the prior error until the new attempt has a definitive result.
func (s *Store) RecordSyncStarted(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sync_status SET last_attempt = ? WHERE id = 1`, time.Now().Unix())
	return err
}

// RecordSyncAttempt records a failed attempt and its error message.
func (s *Store) RecordSyncAttempt(ctx context.Context, errMsg string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sync_status SET
		last_attempt = ?, last_error = ? WHERE id = 1`,
		time.Now().Unix(), errMsg)
	return err
}

// RecordSyncSuccess stamps last_success and clears last_error. Call after a
// successful sync (UpsertModels also updates the model counts).
func (s *Store) RecordSyncSuccess(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sync_status SET
		last_success = ?, last_error = '' WHERE id = 1`,
		time.Now().Unix())
	return err
}

// Stats returns aggregate dashboard metrics.
type Stats struct {
	TotalRequests   int64 `json:"total_requests"`
	TotalPrompt     int64 `json:"total_prompt_tokens"`
	TotalCompletion int64 `json:"total_completion_tokens"`
	// TotalCachedTokens is the sum of upstream-reported prompt cache hit
	// tokens (Anthropic cache_read_input_tokens, OpenAI cached_tokens,
	// Gemini cachedContentTokenCount). Together with TotalPrompt this lets
	// the UI render a cache-hit ratio for the upstream providers.
	TotalCachedTokens int64 `json:"total_cached_tokens"`
	// TotalCacheWriteTokens is the sum of cache WRITE tokens (Anthropic
	// cache_creation only). Writes are an investment premium, not hits.
	TotalCacheWriteTokens int64            `json:"total_cache_write_tokens"`
	TotalCost             float64          `json:"total_cost_usd"`
	AvgLatencyMS          float64          `json:"avg_latency_ms"`
	P95LatencyMS          float64          `json:"p95_latency_ms"`
	RequestsByProvider    map[string]int64 `json:"requests_by_provider"`
}

// ComputeStats aggregates dashboard metrics.
func (s *Store) ComputeStats(ctx context.Context) (*Stats, error) {
	st := &Stats{RequestsByProvider: map[string]int64{}}
	row := s.DB.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(prompt_tokens),0),
			COALESCE(SUM(completion_tokens),0),
			COALESCE(SUM(cost_usd),0),
			COALESCE(AVG(latency_ms),0),
			COALESCE(SUM(cached_tokens),0),
			COALESCE(SUM(cache_write_tokens),0)
		FROM requests`)
	if err := row.Scan(&st.TotalRequests, &st.TotalPrompt, &st.TotalCompletion,
		&st.TotalCost, &st.AvgLatencyMS, &st.TotalCachedTokens, &st.TotalCacheWriteTokens); err != nil {
		return nil, err
	}

	rows, err := s.DB.QueryContext(ctx, `SELECT provider, COUNT(*) FROM requests GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var c int64
		if err := rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		st.RequestsByProvider[p] = c
	}

	// p95 latency
	latRow := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(latency_ms,0) FROM requests
		WHERE latency_ms > 0 ORDER BY latency_ms DESC
		LIMIT 1 OFFSET (SELECT CAST(COUNT(*)*0.05 AS INTEGER) FROM requests WHERE latency_ms > 0)`)
	var p95 float64
	if err := latRow.Scan(&p95); err != nil {
		if err != sql.ErrNoRows {
			return nil, err
		}
	}
	st.P95LatencyMS = p95
	return st, nil
}

// TimeseriesBucket is one data point on a time chart.
type TimeseriesBucket struct {
	TS               int64   `json:"ts"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// CacheStatsRow is one provider×family aggregate for the cache dashboard.
// The JSON contract feeds the WebUI directly, so names match api.ts.
type CacheStatsRow struct {
	CatalogProvider   string  `json:"catalog_provider"`
	Family            string  `json:"family"`
	Requests          int64   `json:"requests"`
	PromptTokens      int64   `json:"prompt_tokens"`
	CachedTokens      int64   `json:"cached_tokens"`
	CacheWriteTokens  int64   `json:"cache_write_tokens"`
	HitRatio          float64 `json:"hit_ratio"`
	CacheSavingsUSD   float64 `json:"cache_savings_usd"`
	FullPriceCostUSD  float64 `json:"full_price_cost_usd"`
	ActualCostUSD     float64 `json:"actual_cost_usd"`
	AvgLatencyMS      float64 `json:"avg_latency_ms"`
	// PriceSource is "reference" when the catalog provider carries no pricing
	// (subscription plans like zai-coding-plan / minimax in models.dev) and
	// savings were computed from the consensus price triple of the same model
	// across other providers. Empty otherwise (direct catalog pricing).
	PriceSource string `json:"price_source,omitempty"`
}

// ComputeCacheStats aggregates cache behavior per catalog provider and model
// family over the last `hours` (0 = all time). Pricing is resolved in two
// steps: (1) direct — the catalog provider's own priced row; (2) reference —
// when that provider carries no pricing (subscription plans like
// zai-coding-plan / minimax in models.dev), the consensus price triple of the
// same model name across all other priced providers. Rows that resolve via
// step 2 are flagged price_source="reference"; models priced nowhere yield 0
// for savings/full-price — never an invented number.
func (s *Store) ComputeCacheStats(ctx context.Context, hours int) ([]CacheStatsRow, error) {
	cutoff := ""
	args := []any{}
	if hours > 0 {
		cutoff = " WHERE r.ts >= ?"
		args = append(args, time.Now().Add(-time.Duration(hours)*time.Hour).Unix())
	}
	q := `
		WITH priced AS (
			SELECT provider, model, cost_input, cost_output, cost_cache_read
			FROM models WHERE has_price = 1
		),
		consensus AS (
			SELECT model, cost_input, cost_output, cost_cache_read FROM (
				SELECT p.model, p.cost_input, p.cost_output, p.cost_cache_read,
					ROW_NUMBER() OVER (
						PARTITION BY p.model
						ORDER BY COUNT(*) DESC, p.cost_input ASC
					) AS rn
				FROM priced p
				GROUP BY p.model, p.cost_input, p.cost_output, p.cost_cache_read
			) WHERE rn = 1
		)
		SELECT
			COALESCE(NULLIF(r.catalog_provider, ''), r.provider, '') AS cat_prov,
			COALESCE(NULLIF(r.model_family, ''), 'unknown', '') AS family,
			COUNT(*),
			COALESCE(SUM(r.prompt_tokens),0),
			COALESCE(SUM(r.cached_tokens),0),
			COALESCE(SUM(r.cache_write_tokens),0),
			COALESCE(SUM(r.cost_usd),0),
			COALESCE(AVG(r.latency_ms),0),
			-- Savings/full-price pick the WHOLE price triple from one source
			-- (direct row → else consensus → else none). Never mix input from
			-- one provider with cache_read from another.
			COALESCE(SUM(CASE
				WHEN d.model IS NOT NULL AND d.cost_input > d.cost_cache_read
					THEN r.cached_tokens * (d.cost_input - d.cost_cache_read) / 1000000.0
				WHEN d.model IS NULL AND c.model IS NOT NULL AND c.cost_input > c.cost_cache_read
					THEN r.cached_tokens * (c.cost_input - c.cost_cache_read) / 1000000.0
				ELSE 0 END),0) AS savings,
			COALESCE(SUM(CASE
				WHEN d.model IS NOT NULL
					THEN (r.prompt_tokens * d.cost_input + r.completion_tokens * d.cost_output) / 1000000.0
				WHEN c.model IS NOT NULL
					THEN (r.prompt_tokens * c.cost_input + r.completion_tokens * c.cost_output) / 1000000.0
				ELSE 0 END),0) AS full_price,
			MAX(CASE WHEN d.model IS NULL AND c.model IS NOT NULL THEN 1 ELSE 0 END) AS used_ref
		FROM requests r
		LEFT JOIN priced d
			ON d.provider = COALESCE(NULLIF(r.catalog_provider, ''), r.provider, '')
		   AND d.model = COALESCE(NULLIF(r.catalog_model, ''), r.model)
		LEFT JOIN consensus c
			ON c.model = COALESCE(NULLIF(r.catalog_model, ''), r.model)` + cutoff + `
		GROUP BY cat_prov, family
		ORDER BY SUM(r.cached_tokens) DESC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CacheStatsRow
	for rows.Next() {
		var r CacheStatsRow
		var usedRef int
		if err := rows.Scan(&r.CatalogProvider, &r.Family, &r.Requests, &r.PromptTokens,
			&r.CachedTokens, &r.CacheWriteTokens, &r.ActualCostUSD, &r.AvgLatencyMS,
			&r.CacheSavingsUSD, &r.FullPriceCostUSD, &usedRef); err != nil {
			return nil, err
		}
		if r.PromptTokens > 0 {
			r.HitRatio = float64(r.CachedTokens) / float64(r.PromptTokens)
		}
		if usedRef == 1 {
			r.PriceSource = "reference"
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Timeseries returns per-hour aggregates over the last `hours`.
func (s *Store) Timeseries(ctx context.Context, hours int) ([]TimeseriesBucket, error) {
	cutoff := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	rows, err := s.DB.QueryContext(ctx, `
		SELECT
			(ts / 3600) * 3600 AS bucket,
			COUNT(*),
			COALESCE(SUM(prompt_tokens),0),
			COALESCE(SUM(completion_tokens),0),
			COALESCE(SUM(cost_usd),0)
		FROM requests WHERE ts >= ?
		GROUP BY bucket ORDER BY bucket ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimeseriesBucket
	for rows.Next() {
		var b TimeseriesBucket
		if err := rows.Scan(&b.TS, &b.Requests, &b.PromptTokens, &b.CompletionTokens, &b.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// AsJSON marshals v with json.Marshal (helper used by API handlers).
func AsJSON(v any) ([]byte, error) { return json.Marshal(v) }
