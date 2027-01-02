package executor

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
)

func TestConolCookieModelEffort(t *testing.T) {
	if got := conolCookie("Cookie: token-only"); got != "__Secure-better-auth.session_token=token-only" {
		t.Fatalf("cookie = %q", got)
	}
	model, effort := conolModel("cnl/claude-sonnet-5-xhigh", nil)
	if model != "claude-sonnet-5" || effort != "high" {
		t.Fatalf("model=%q effort=%q", model, effort)
	}
}

func TestForwardConolWeb(t *testing.T) {
	SetWebExecutorsEnabled(true)
	t.Cleanup(func() { SetWebExecutorsEnabled(false) })

	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if got := r.Header.Get("cookie"); got != "session=abc" {
			t.Errorf("cookie = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/sessions":
			_, _ = w.Write([]byte(`{"sessionId":"ses-1"}`))
		case strings.HasSuffix(r.URL.Path, "/model"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte("data: {\"type\":\"stream_event\",\"delta\":\"conol\"}\n" +
				"data: {\"type\":\"stages\",\"stages\":[{\"logs\":[{\"content\":{\"text\":\"conol-ok\"}}]}]}\n" +
				"data: {\"type\":\"done\"}\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	req := &Request{
		Ctx:    proxy.WithAllowLoopback(context.Background()),
		Client: server.Client(),
		APIKey: "session=abc",
		Body:   []byte(`{"model":"conol-web/claude-sonnet-5","messages":[{"role":"user","content":"hi"}]}`),
		Config: &providers.ProviderConfig{BaseURL: server.URL + "/api/sessions", AuthHeader: "Cookie", AuthScheme: "raw"},
	}
	rec := httptest.NewRecorder()
	if err := ForwardConolWeb(rec, req); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "conol-ok") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	var parsed map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &parsed) != nil {
		t.Fatalf("invalid completion: %s", rec.Body.String())
	}
	if len(paths) < 6 {
		t.Fatalf("paths = %v", paths)
	}
}

// errorReadCloser fails every Read so the body-read error path is exercised.
type errorReadCloser struct{}

func (errorReadCloser) Read([]byte) (int, error) { return 0, errors.New("body exploded") }
func (errorReadCloser) Close() error             { return nil }

// A body read error on a 200 must be reported as a read failure, not as
// "conol upstream HTTP 200"; a real non-2xx still reports the status.
func TestConolDoDistinguishesBodyReadErrorFromStatus(t *testing.T) {
	okClient := &http.Client{Transport: roundTripFunc(func(*http.Request) *http.Response {
		return &http.Response{StatusCode: http.StatusOK, Body: errorReadCloser{}, Header: http.Header{}}
	})}
	_, err := conolDo(context.Background(), okClient, http.MethodGet, "http://conol.test", "", "", "", nil)
	if err == nil {
		t.Fatal("conolDo swallowed a body read error on HTTP 200")
	}
	if !strings.Contains(err.Error(), "read body") || !strings.Contains(err.Error(), "body exploded") {
		t.Fatalf("error = %q, want the read failure", err)
	}
	if strings.Contains(err.Error(), "HTTP 200") {
		t.Fatalf("error = %q, must not report a status error for HTTP 200", err)
	}

	badClient := &http.Client{Transport: roundTripFunc(func(*http.Request) *http.Response {
		return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("nope")), Header: http.Header{}}
	})}
	_, err = conolDo(context.Background(), badClient, http.MethodGet, "http://conol.test", "", "", "", nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("error = %v, want the upstream status", err)
	}
}

// With web executors disabled the lane must refuse before it uses the stored
// Conol cookie, like every other web-session lane.
func TestForwardConolWebHonorsWebExecutorGate(t *testing.T) {
	SetWebExecutorsEnabled(false)
	t.Setenv("ENABLE_WEB_EXECUTORS", "")
	t.Cleanup(func() { SetWebExecutorsEnabled(false) })

	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer server.Close()

	req := &Request{
		Ctx:    proxy.WithAllowLoopback(context.Background()),
		Client: server.Client(),
		APIKey: "session=abc",
		Body:   []byte(`{"model":"conol-web/claude-sonnet-5","messages":[{"role":"user","content":"hi"}]}`),
		Config: &providers.ProviderConfig{BaseURL: server.URL + "/api/sessions"},
	}
	rec := httptest.NewRecorder()
	if err := ForwardConolWeb(rec, req); err == nil {
		t.Fatal("conol-web ran while web executors were disabled")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if hits != 0 {
		t.Fatalf("upstream touched %d times while disabled", hits)
	}
}
