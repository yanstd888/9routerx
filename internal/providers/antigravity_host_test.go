// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import "testing"

// TestAntigravityChatHostIsDaily pins the chat BaseURL for the Antigravity and
// Gemini CLI lanes to the daily Cloud Code host. Chat was moved to
// cloudcode-pa.googleapis.com in v1.11.0, where entitled accounts answered 429
// RESOURCE_EXHAUSTED while quota remained; the daily host serves the same
// accounts (issue #519). Usage, discovery and media RPCs keep their own hosts.
func TestAntigravityChatHostIsDaily(t *testing.T) {
	want := map[string]string{
		"antigravity": "https://daily-cloudcode-pa.googleapis.com",
		"gemini-cli":  "https://daily-cloudcode-pa.googleapis.com/v1internal",
	}
	for id, baseURL := range want {
		cfg, ok := KnownProviders[id]
		if !ok {
			t.Fatalf("provider %q missing from KnownProviders", id)
		}
		if cfg.BaseURL != baseURL {
			t.Errorf("provider %q BaseURL = %q, want %q", id, cfg.BaseURL, baseURL)
		}
	}
}
