// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTraeAllowedLoginOrigin(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		allowed bool
	}{
		{"bare host", "api.trae.ai", "https://api.trae.ai", true},
		{"https origin", "https://api.trae.ai", "https://api.trae.ai", true},
		{"case folded", "https://API.TRAE.AI", "https://api.trae.ai", true},
		{"path dropped", "https://api.trae.ai/cloudide/api", "https://api.trae.ai", true},
		{"userinfo dropped", "https://user:pass@www.trae.ai", "https://www.trae.ai", true},
		{"backslash before at", `https://evil.com\@api.trae.ai`, "", false},
		{"userinfo then backslash", `https://x@api.trae.ai\@evil.com`, "", false},
		{"lookalike suffix", "https://api.trae.ai.evil.com", "", false},
		{"http scheme", "http://api.trae.ai", "", false},
		{"unlisted origin", "https://evil.com", "", false},
		{"empty", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := traeAllowedLoginOrigin(tt.raw)
			if ok != tt.allowed || got != tt.want {
				t.Fatalf("traeAllowedLoginOrigin(%q) = %q, %v; want %q, %v", tt.raw, got, ok, tt.want, tt.allowed)
			}
		})
	}
}

// TestHandleTraeAuthorize_BuildsURLFromAllowedOrigin pins that the browser URL
// is rebuilt from the validated origin, not from the raw upstream string: a
// path appended to an allowed host must not survive into the URL.
func TestHandleTraeAuthorize_BuildsURLFromAllowedOrigin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Result":{"LoginHost":"https://api.trae.ai/evil/path"}}`))
	}))
	defer srv.Close()
	prev := traeGuidanceURLs
	traeGuidanceURLs = []string{srv.URL}
	t.Cleanup(func() { traeGuidanceURLs = prev })

	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("GET", "/api/oauth/trae/authorize", nil)
	rec := httptest.NewRecorder()
	handler.HandleTraeAuthorize(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"authUrl":"https://api.trae.ai/authorization?`) {
		t.Errorf("authUrl not built from the validated origin: %s", body)
	}
	if strings.Contains(body, `"authUrl":"https://api.trae.ai/evil`) {
		t.Errorf("raw loginHost path leaked into the URL: %s", body)
	}
}

// TestHandleTraeAuthorize_RejectsUserinfoBackslashHost pins the bypass shape
// from triage finding 204: the parsed Host is allowlisted while the raw string
// would send the browser to evil.com.
func TestHandleTraeAuthorize_RejectsUserinfoBackslashHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Result":{"LoginHost":"https://x@api.trae.ai\\@evil.com"}}`))
	}))
	defer srv.Close()
	prev := traeGuidanceURLs
	traeGuidanceURLs = []string{srv.URL}
	t.Cleanup(func() { traeGuidanceURLs = prev })

	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("GET", "/api/oauth/trae/authorize", nil)
	rec := httptest.NewRecorder()
	handler.HandleTraeAuthorize(rec, req)

	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "evil.com") {
		t.Errorf("userinfo/backslash loginHost was accepted: %d %s", rec.Code, rec.Body.String())
	}
}
