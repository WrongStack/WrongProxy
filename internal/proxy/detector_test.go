package proxy

import "testing"

func TestDetect_CanonicalProviders(t *testing.T) {
	compat := map[string]Compat{} // empty registry
	cases := []struct {
		path     string
		wantProv Provider
		wantHost string // substring of BaseURL
	}{
		{"api.openai.com/v1/chat/completions", ProviderOpenAI, "api.openai.com"},
		{"api.anthropic.com/v1/messages", ProviderAnthropic, "api.anthropic.com"},
		{"generativelanguage.googleapis.com/v1beta/models/foo:generateContent", ProviderGemini, "generativelanguage"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			r, ok := Detect(c.path, compat)
			if !ok {
				t.Fatalf("Detect(%q) returned !ok", c.path)
			}
			if r.Provider != c.wantProv {
				t.Errorf("provider = %s, want %s", r.Provider, c.wantProv)
			}
			if !contains(r.BaseURL, c.wantHost) {
				t.Errorf("BaseURL = %s, want substring %s", r.BaseURL, c.wantHost)
			}
		})
	}
}

func TestDetect_NamedOverride(t *testing.T) {
	// A registry entry named "openai" should redirect api.openai.com to the mock URL.
	compat := map[string]Compat{
		"openai": {Name: "openai", BaseURL: "http://127.0.0.1:19001", Key: "sk-mock"},
	}
	r, ok := Detect("api.openai.com/v1/chat/completions", compat)
	if !ok {
		t.Fatal("Detect returned !ok")
	}
	if r.Provider != ProviderCompat {
		t.Errorf("provider = %s, want %s", r.Provider, ProviderCompat)
	}
	if r.BaseURL != "http://127.0.0.1:19001" {
		t.Errorf("BaseURL = %s, want http://127.0.0.1:19001", r.BaseURL)
	}
	if r.Key != "sk-mock" {
		t.Errorf("Key = %s, want sk-mock", r.Key)
	}
	if r.CompatName != "openai" {
		t.Errorf("CompatName = %s, want openai", r.CompatName)
	}
}

func TestDetect_HostSuffixOverride(t *testing.T) {
	// A registry entry whose BaseURL shares the same host should win.
	compat := map[string]Compat{
		"zhipu": {Name: "zhipu", BaseURL: "https://api.z.ai", Key: "k"},
	}
	r, ok := Detect("api.z.ai/paas/v4/chat/completions", compat)
	if !ok {
		t.Fatal("Detect returned !ok")
	}
	if r.Provider != ProviderCompat || r.BaseURL != "https://api.z.ai" {
		t.Errorf("route = %+v, want ProviderCompat + https://api.z.ai", r)
	}
}

func TestDetect_TransparentFallback(t *testing.T) {
	compat := map[string]Compat{}
	cases := []string{
		"api.example.com/v1/chat",
		"llm.example.org/chat",
		"chat.example.net/x",
		"gateway.example.io/x",
		"models.example.com/v1/generate",
	}
	for _, p := range cases {
		t.Run(p, func(t *testing.T) {
			r, ok := Detect(p, compat)
			if !ok {
				t.Fatalf("Detect(%q) returned !ok", p)
			}
			if r.Provider != ProviderCompat {
				t.Errorf("provider = %s, want %s", r.Provider, ProviderCompat)
			}
		})
	}
}

func TestDetect_AnyHost(t *testing.T) {
	r, ok := Detect("random-host.example/foo", nil)
	if !ok || r.BaseURL != "https://random-host.example" {
		t.Errorf("Detect transparent route = %+v, %v", r, ok)
	}
}

func TestDetect_NoPath(t *testing.T) {
	r, ok := Detect("just-a-host", map[string]Compat{})
	if ok {
		t.Errorf("Detect should reject paths with no slash, got %+v", r)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
