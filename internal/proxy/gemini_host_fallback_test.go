package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
)

type hostRoundTripper struct {
	statusByHost map[string]int
	seen         []string
}

func (h *hostRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	h.seen = append(h.seen, req.URL.Host)
	status := h.statusByHost[req.URL.Host]
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"response":{"candidates":[]}}`)),
		Request:    req,
	}, nil
}

// TestForwardGeminiHostFallback: when the daily host is gone (404), the
// same request retries once on the current host; a quota 429 from the
// daily host is final and never retries.
func TestForwardGeminiHostFallback(t *testing.T) {
	body := `{"model":"gemini-helium-medium","messages":[{"role":"user","content":"hi"}]}`
	cfg := &providers.ProviderConfig{BaseURL: antigravityDailyBaseURL}

	rt := &hostRoundTripper{statusByHost: map[string]int{
		"daily-cloudcode-pa.googleapis.com": http.StatusNotFound,
		"cloudcode-pa.googleapis.com":       http.StatusOK,
	}}
	resp, err := ForwardGemini(context.Background(), &http.Client{Transport: rt}, cfg, "tok", body, false, "proj", "gemini-helium-medium")
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback status = %d, want 200", resp.StatusCode)
	}
	if len(rt.seen) != 2 || rt.seen[1] != "cloudcode-pa.googleapis.com" {
		t.Fatalf("hosts tried = %v, want daily then cloudcode", rt.seen)
	}

	rt = &hostRoundTripper{statusByHost: map[string]int{
		"daily-cloudcode-pa.googleapis.com": http.StatusTooManyRequests,
		"cloudcode-pa.googleapis.com":       http.StatusOK,
	}}
	if _, err := ForwardGemini(context.Background(), &http.Client{Transport: rt}, cfg, "tok", body, false, "proj", "gemini-helium-medium"); err == nil {
		t.Fatal("429: want error, got nil")
	}
	if len(rt.seen) != 1 {
		t.Fatalf("429 hosts tried = %v, want daily only", rt.seen)
	}
}

// TestForwardGeminiFallback429DoesNotForgeQuota: daily 404 retried on the
// fallback host, which answers 429 to entitled Starter accounts. The error
// that surfaces must stay the daily 404, never a quota verdict the handler
// would block the model for.
func TestForwardGeminiFallback429DoesNotForgeQuota(t *testing.T) {
	body := `{"model":"gemini-helium-medium","messages":[{"role":"user","content":"hi"}]}`
	cfg := &providers.ProviderConfig{BaseURL: antigravityDailyBaseURL}
	rt := &hostRoundTripper{statusByHost: map[string]int{
		"daily-cloudcode-pa.googleapis.com": http.StatusNotFound,
		"cloudcode-pa.googleapis.com":       http.StatusTooManyRequests,
	}}
	_, err := ForwardGemini(context.Background(), &http.Client{Transport: rt}, cfg, "tok", body, false, "proj", "gemini-helium-medium")
	if err == nil {
		t.Fatal("want error, got nil")
	}
	var uErr *UpstreamError
	if !errors.As(err, &uErr) || uErr.StatusCode != http.StatusNotFound {
		t.Fatalf("surfaced error = %v, want daily 404 UpstreamError", err)
	}
	if len(rt.seen) != 2 {
		t.Fatalf("hosts tried = %v, want daily then fallback", rt.seen)
	}
}

// TestForwardGeminiTranslateErrorDoesNotRetry: a deterministic local error
// (untranslatable body) must not be retried on the fallback host.
func TestForwardGeminiTranslateErrorDoesNotRetry(t *testing.T) {
	cfg := &providers.ProviderConfig{BaseURL: antigravityDailyBaseURL}
	rt := &hostRoundTripper{statusByHost: map[string]int{
		"daily-cloudcode-pa.googleapis.com": http.StatusOK,
		"cloudcode-pa.googleapis.com":       http.StatusOK,
	}}
	if _, err := ForwardGemini(context.Background(), &http.Client{Transport: rt}, cfg, "tok", `{not json`, false, "proj", "gemini-helium-medium"); err == nil {
		t.Fatal("want translate error, got nil")
	}
	if len(rt.seen) != 0 {
		t.Fatalf("hosts tried = %v, want none for a local error", rt.seen)
	}
}

type urlCaptureRoundTripper struct{ urls []string }

func (u *urlCaptureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	u.urls = append(u.urls, req.URL.String())
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"response":{"candidates":[]}}`)),
		Request:    req,
	}, nil
}

// TestGeminiCLIRequestURLNotDoubled pins the final request URL for the
// gemini-cli registry entry: exactly one /v1internal segment. A stored
// baseUrl still carrying the suffix must normalize to the same URL.
func TestGeminiCLIRequestURLNotDoubled(t *testing.T) {
	body := `{"model":"gemini-3-flash-preview","messages":[{"role":"user","content":"hi"}]}`
	reg, ok := providers.KnownProviders["gemini-cli"]
	if !ok {
		t.Fatal("gemini-cli missing from registry")
	}
	for _, base := range []string{reg.BaseURL, reg.BaseURL + "/v1internal"} {
		cfg := &providers.ProviderConfig{BaseURL: base}
		rt := &urlCaptureRoundTripper{}
		resp, err := ForwardGemini(context.Background(), &http.Client{Transport: rt}, cfg, "tok", body, false, "proj", "gemini-3-flash-preview")
		if err != nil {
			t.Fatalf("base %q: %v", base, err)
		}
		_ = resp.Body.Close()
		want := "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent"
		if len(rt.urls) != 1 || rt.urls[0] != want {
			t.Fatalf("base %q: urls = %v, want [%s]", base, rt.urls, want)
		}
	}
}
