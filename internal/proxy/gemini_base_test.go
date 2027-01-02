// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
)

// TestForwardGemini_NormalizesBaseURLVersion pins that a stored base URL which
// already carries a Gemini version segment (or an OpenAI-compatible path) does
// not get a second version appended.
func TestForwardGemini_NormalizesBaseURLVersion(t *testing.T) {
	const body = `{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hi"}]}`
	cases := []struct {
		name      string
		basePath  string
		projectID string
		wantPath  string
	}{
		{"trailing v1beta", "/v1beta", "", "/v1beta/models/gemini-2.5-flash:generateContent"},
		{"trailing v1", "/v1", "", "/v1beta/models/gemini-2.5-flash:generateContent"},
		{"openai compat path", "/v1beta/openai/chat/completions", "", "/v1beta/models/gemini-2.5-flash:generateContent"},
		{"trailing slash", "/", "", "/v1beta/models/gemini-2.5-flash:generateContent"},
		{"v1internal with project", "/v1internal", "proj-1", "/v1internal:generateContent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPath := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath <- r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"candidates":[]}`))
			}))
			defer srv.Close()

			cfg := &providers.ProviderConfig{BaseURL: srv.URL + tc.basePath}
			resp, err := ForwardGemini(context.Background(), srv.Client(), cfg, "ya29.fake", body, false, tc.projectID, "gemini-2.5-flash")
			if err != nil {
				t.Fatalf("ForwardGemini() error = %v", err)
			}
			_ = resp.Body.Close()

			if got := <-gotPath; got != tc.wantPath {
				t.Errorf("upstream path = %q, want %q", got, tc.wantPath)
			}
		})
	}
}
