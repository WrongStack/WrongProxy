// Package proxy implements the transparent AI-API reverse proxy for WrongProxy.
package proxy

import (
	"strings"
)

// Provider identifies an upstream API family.
type Provider string

const (
	ProviderOpenAI    Provider = "openai"
	ProviderAnthropic Provider = "anthropic"
	ProviderGemini    Provider = "gemini"
	ProviderCompat    Provider = "openai-compatible"
)

// Route describes where to forward a request.
type Route struct {
	Provider Provider
	BaseURL  string // e.g. https://api.openai.com
	Key      string
	// CompatName is set for ProviderCompat so we can log the user-defined label.
	CompatName string
}

// Detect derives the upstream from the proxy URL path.
//
// Path shape under WrongProxy is:
//
//	/proxy/<host>/<path...>
//
// Examples (after the /proxy/ prefix is stripped):
//
//	api.openai.com/v1/chat/completions     -> openai
//	api.anthropic.com/v1/messages          -> anthropic
//	generativelanguage.googleapis.com/...  -> gemini
//	api.z.ai/paas/v4/chat/completions      -> openai-compatible (lookup by host)
func Detect(proxyPath string, compat map[string]Compat) (Route, bool) {
	// proxyPath is the part after /proxy/ (already stripped)
	proxyPath = strings.TrimPrefix(proxyPath, "/")
	firstSlash := strings.Index(proxyPath, "/")
	if firstSlash < 0 {
		return Route{}, false
	}
	host := proxyPath[:firstSlash]
	_ = proxyPath[firstSlash+1:] // remaining path is forwarded by upstream.go via proxyPath slicing

	// Optional internal overrides are used by tests and embedded callers.
	for _, c := range compat {
		// An override whose BaseURL shares the incoming host wins.
		if strings.HasSuffix(c.BaseURL, host) || strings.Contains(c.BaseURL, "//"+host) {
			return Route{
				Provider:   ProviderCompat,
				BaseURL:    strings.TrimRight(c.BaseURL, "/"),
				Key:        c.Key,
				CompatName: c.Name,
			}, true
		}
		// A named override can redirect a canonical provider.
		switch c.Name {
		case "openai":
			if host == "api.openai.com" {
				return Route{
					Provider: ProviderCompat, BaseURL: strings.TrimRight(c.BaseURL, "/"),
					Key: c.Key, CompatName: c.Name,
				}, true
			}
		case "anthropic":
			if host == "api.anthropic.com" {
				return Route{
					Provider: ProviderCompat, BaseURL: strings.TrimRight(c.BaseURL, "/"),
					Key: c.Key, CompatName: c.Name,
				}, true
			}
		case "gemini":
			if host == "generativelanguage.googleapis.com" {
				return Route{
					Provider: ProviderCompat, BaseURL: strings.TrimRight(c.BaseURL, "/"),
					Key: c.Key, CompatName: c.Name,
				}, true
			}
		}
	}

	switch {
	case host == "api.openai.com":
		return Route{Provider: ProviderOpenAI, BaseURL: "https://api.openai.com", Key: lookupCompat(compat, "openai")}, true
	case host == "api.anthropic.com":
		return Route{Provider: ProviderAnthropic, BaseURL: "https://api.anthropic.com", Key: lookupCompat(compat, "anthropic")}, true
	case host == "generativelanguage.googleapis.com":
		return Route{Provider: ProviderGemini, BaseURL: "https://generativelanguage.googleapis.com", Key: lookupCompat(compat, "gemini")}, true
	}
	// A transparent proxy forwards every syntactically valid host.
	if host == "" || strings.ContainsAny(host, "\\/?#@") {
		return Route{}, false
	}
	return Route{Provider: ProviderCompat, BaseURL: "https://" + host, CompatName: host}, true
}

// Compat is an optional internal route override for embedded callers and tests.
type Compat struct {
	Name    string
	BaseURL string
	Key     string
}

func lookupCompat(m map[string]Compat, provider string) string {
	if c, ok := m[provider]; ok {
		return c.Key
	}
	return ""
}
