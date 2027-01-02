package providers_test

import (
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
)

// TestAntigravityChatHostIsDaily pins the chat BaseURL for the Antigravity
// and Gemini CLI lanes to the daily Cloud Code host. Moving chat to
// cloudcode-pa.googleapis.com (8d8fe421, v1.11.0) made every account answer
// 429 RESOURCE_EXHAUSTED while quota remained (issue #519); the daily host
// serves the same accounts. Usage/discovery RPCs keep their own hosts.
//
// The registry BaseURL carries no /v1internal suffix — the
// request builder appends it — so the final URL has exactly one
// /v1internal segment. Pin both the registry value and the final URL.
func TestAntigravityChatHostIsDaily(t *testing.T) {
	want := map[string]string{
		"antigravity": "https://daily-cloudcode-pa.googleapis.com",
		"gemini-cli":  "https://daily-cloudcode-pa.googleapis.com",
	}
	for id, baseURL := range want {
		cfg, ok := providers.KnownProviders[id]
		if !ok {
			t.Fatalf("provider %q missing from KnownProviders", id)
		}
		if cfg.BaseURL != baseURL {
			t.Errorf("provider %q BaseURL = %q, want %q", id, cfg.BaseURL, baseURL)
		}
		finalURL := cfg.BaseURL + "/v1internal:generateContent"
		if wantURL := "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent"; finalURL != wantURL {
			t.Errorf("provider %q final URL = %q, want %q", id, finalURL, wantURL)
		}
	}
}
