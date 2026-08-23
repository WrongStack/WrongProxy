// Package catalog matches proxied request URLs against the synced models.dev
// provider list and resolves (provider, model, family) for captured requests.
//
// The core distinction it handles: models.dev exposes *base* URLs (e.g.
// https://api.z.ai/paas/v4) while proxied requests carry *full* URLs
// (https://api.z.ai/paas/v4/chat/completions). Matching is therefore
// host-exact + longest-path-prefix, never substring.
//
// Canonical providers (openai, anthropic, google) ship no "api" field in the
// models.dev document, so their hosts are hard-coded as fallbacks; everything
// else is derived from the synced provider table.
package catalog

import (
	"regexp"
	"sort"
	"strings"
)

// ProviderInfo is one models.dev provider entry relevant to routing.
type ProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	API  string `json:"api"` // base URL, may include a path prefix (…/paas/v4)
}

// ModelInfo is one models.dev model entry relevant to resolution.
type ModelInfo struct {
	ID      string `json:"id"`     // provider/modelKey as stored in the models table
	Provider string `json:"provider"`
	Model   string `json:"model"`  // models.dev model key (may itself contain "/", e.g. openrouter keys)
	Family  string `json:"family"` // models.dev family, may be ""
}

// hostEntry is one (host → provider, pathPrefix) routing candidate.
type hostEntry struct {
	provider   string
	pathPrefix string // "" or "/paas/v4" style, no trailing slash
}

// Snapshot is an immutable matching structure. Rebuilt after every models.dev
// sync; never mutated in place so request-time lookups need no locking.
type Snapshot struct {
	byHost     map[string][]hostEntry // host → candidates (longest prefix first)
	byProvider map[string][]ModelInfo // provider id → models
	byKey      map[string]ModelInfo   // provider + "/" + modelKey → model
	byModel    map[string]ModelInfo   // modelKey → representative entry across ALL providers
}

// canonicalHosts covers providers whose models.dev entry has no "api" field.
var canonicalHosts = map[string]string{
	"api.openai.com":                    "openai",
	"api.anthropic.com":                 "anthropic",
	"generativelanguage.googleapis.com": "google",
}

// NewSnapshot builds the matcher from the synced catalog rows.
func NewSnapshot(providers []ProviderInfo, models []ModelInfo) *Snapshot {
	s := &Snapshot{
		byHost:     map[string][]hostEntry{},
		byProvider: map[string][]ModelInfo{},
		byKey:      map[string]ModelInfo{},
		byModel:    map[string]ModelInfo{},
	}
	for host, pid := range canonicalHosts {
		s.byHost[host] = append(s.byHost[host], hostEntry{provider: pid})
	}
	for _, p := range providers {
		host, prefix, ok := splitBaseURL(p.API)
		if !ok || host == "" {
			continue
		}
		// A canonical host with a real api field still routes to the same
		// provider; dedupe identical (provider, prefix) pairs.
		dup := false
		for _, e := range s.byHost[host] {
			if e.provider == p.ID && e.pathPrefix == prefix {
				dup = true
				break
			}
		}
		if !dup {
			s.byHost[host] = append(s.byHost[host], hostEntry{provider: p.ID, pathPrefix: prefix})
		}
	}
	// Longest path prefix first so /paas/v4 beats "" on shared hosts.
	for host := range s.byHost {
		entries := s.byHost[host]
		sort.SliceStable(entries, func(i, j int) bool {
			return len(entries[i].pathPrefix) > len(entries[j].pathPrefix)
		})
		s.byHost[host] = entries
	}
	for _, m := range models {
		s.byProvider[m.Provider] = append(s.byProvider[m.Provider], m)
		s.byKey[m.Provider+"/"+m.Model] = m
		// Cross-provider index for the family fallback: a provider serving a
		// model its own models.dev slice doesn't list (e.g. minimax relaying
		// "gpt-5.6-terra") still deserves that model's curated family from
		// the providers that do list it. Families are consistent across
		// providers for the same key; prefer a non-empty family, keep the
		// first entry otherwise (synced order → deterministic).
		if cur, ok := s.byModel[m.Model]; !ok || (cur.Family == "" && m.Family != "") {
			s.byModel[m.Model] = m
		}
	}
	return s
}

// splitBaseURL extracts host and normalized path prefix from a models.dev
// "api" value. "https://api.z.ai/paas/v4" → ("api.z.ai", "/paas/v4", true);
// "https://api.deepseek.com" → ("api.deepseek.com", "", true).
func splitBaseURL(api string) (host, prefix string, ok bool) {
	api = strings.TrimSpace(api)
	if api == "" {
		return "", "", false
	}
	api = strings.TrimPrefix(strings.TrimPrefix(api, "https://"), "http://")
	// Tolerate a leading host:port only shape.
	if i := strings.IndexAny(api, "/?#"); i >= 0 {
		host, rest := api[:i], api[i:]
		if rest[0] != '/' {
			return "", "", false // query-only garbage
		}
		prefix = strings.TrimRight(rest, "/")
		return strings.ToLower(host), prefix, host != ""
	}
	return strings.ToLower(api), "", true
}

// MatchURL maps a full request URL (split into host and path) to a catalog
// provider id. path must start with "/" (or be empty for host-only routing).
// Returns "" when no catalog provider claims the URL.
func (s *Snapshot) MatchURL(host, path string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	entries, ok := s.byHost[host]
	if !ok {
		return ""
	}
	for _, e := range entries {
		if e.pathPrefix == "" {
			return e.provider
		}
		if path == e.pathPrefix || strings.HasPrefix(path, e.pathPrefix+"/") {
			return e.provider
		}
	}
	return ""
}

// dateSuffix matches trailing -YYYYMMDD version stamps some providers append.
var dateSuffix = regexp.MustCompile(`-\d{8}$`)

// ResolveModel finds the catalog entry for a model string as sent by the
// client. Tolerated variations, in order:
//
//  1. exact key (provider + "/" + raw)
//  2. aggregator request keys: raw "openai/gpt-4o" under provider openrouter
//     → base-segment lookup, then cross-provider prefix lookup
//  3. trailing -YYYYMMDD stamps: strip and retry
//  4. catalog-side date stamps: request "claude-sonnet-4-5" matches catalog
//     "claude-sonnet-4-5-20250929" (deterministic: shortest dated key wins)
//  5. aggregator bare names: "gpt-4o" under openrouter matches catalog key
//     "openai/gpt-4o" by base-segment equality
//
// Anything else (a made-up variant like "gpt-4o-9999-latest") resolves to
// nothing — an honest miss beats a wrong family attribution.
func (s *Snapshot) ResolveModel(providerID, raw string) (ModelInfo, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || providerID == "" {
		return ModelInfo{}, false
	}
	if m, ok := s.byKey[providerID+"/"+raw]; ok {
		return m, true
	}
	// Aggregator keys carry their own "vendor/model" shape.
	if i := strings.LastIndex(raw, "/"); i > 0 {
		prefix, base := raw[:i], raw[i+1:]
		if m, ok := s.byKey[providerID+"/"+base]; ok {
			return m, true
		}
		if m, ok := s.byKey[prefix+"/"+base]; ok {
			return m, true
		}
	}
	// Trailing -YYYYMMDD stamps on the request name.
	if dateSuffix.MatchString(raw) {
		stripped := dateSuffix.ReplaceAllString(raw, "")
		if m, ok := s.byKey[providerID+"/"+stripped]; ok {
			return m, true
		}
		raw = stripped
	}
	// Catalog-side date stamps and aggregator bare names: compare base
	// segments, shortest winning key first for determinism.
	best, bestLen := ModelInfo{}, -1
	for _, m := range s.byProvider[providerID] {
		key := m.Model
		if dateSuffix.MatchString(key) {
			key = dateSuffix.ReplaceAllString(key, "")
		}
		kb := key
		if i := strings.LastIndex(kb, "/"); i >= 0 {
			kb = kb[i+1:]
		}
		if kb != raw && key != raw {
			continue
		}
		if bestLen < 0 || len(m.Model) < bestLen {
			best, bestLen = m, len(m.Model)
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	// Cross-provider fallback: this provider's slice doesn't list the model
	// at all, but other providers' slices do (relays and coding-plan
	// endpoints serving third-party models — e.g. minimax relaying
	// "gpt-5.6-terra", which only openrouter-style slices list). The model
	// key is the exact same string, so the resolved key stays honest; the
	// curated family beats a name-derived guess. Still exact-match only.
	if m, ok := s.byModel[raw]; ok {
		return m, true
	}
	return ModelInfo{}, false
}

// FamilyFor returns the family for a resolved model, falling back to a
// name-derived family when models.dev omitted the field. The heuristic keeps
// leading name segments up to the first version-like segment: "glm-5.2" →
// "glm", "claude-sonnet-4-5" → "claude-sonnet", "gemini-3-pro" → "gemini".
func FamilyFor(m ModelInfo) string {
	if m.Family != "" {
		return m.Family
	}
	return DeriveFamily(m.Model)
}

// DeriveFamily guesses a family from a model key. Exported so backfill and
// the WebUI can agree on the fallback shape.
func DeriveFamily(model string) string {
	model = strings.TrimSpace(model)
	model = dateSuffix.ReplaceAllString(model, "")
	if model == "" {
		return ""
	}
	parts := strings.Split(model, "-")
	kept := parts[:0]
	for i, p := range parts {
		if i > 0 && versionish(p) {
			break
		}
		kept = append(kept, p)
	}
	if len(kept) == 0 {
		return parts[0]
	}
	return strings.Join(kept, "-")
}

// versionish reports whether a hyphen segment looks like a version marker
// ("5.2", "4", "35b", "k2.7") rather than a name ("mini", "pro", "flash",
// "qwen3.5"). Rule: contains a digit AND (starts with a digit or has at most
// one letter) — "k2.7" is version-like, "qwen3.5" is a name.
func versionish(seg string) bool {
	if seg == "" {
		return false
	}
	letters := 0
	digits := false
	for _, r := range seg {
		switch {
		case r >= '0' && r <= '9':
			digits = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			letters++
		case r == '.':
			// dot inside a version number is fine
		default:
			return false
		}
	}
	return digits && (seg[0] >= '0' && seg[0] <= '9' || letters <= 1)
}
