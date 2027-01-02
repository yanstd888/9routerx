// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
)

// Oversized non-stream upstream bodies must error explicitly on every
// executor lane, never come back silently truncated and forwarded as if
// whole (cap+1 bytes, one past MaxUpstreamBodyBytes).

func oversizedBody() []byte {
	return bytes.Repeat([]byte("x"), int(constants.MaxUpstreamBodyBytes)+1)
}

func TestClaudeMessagesNonStreamOversizedBodyErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	req := &Request{Ctx: context.Background(), TranslateResp: true}
	err := handleClaudeMessagesNonStream(rec, req, bytes.NewReader(oversizedBody()))
	if err == nil {
		t.Fatal("oversized claude non-stream body: want error, got nil (silently truncated)")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want it to name the cap", err)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("wrote %d truncated bytes to the client", rec.Body.Len())
	}
}

func TestCodebuddyNonStreamOversizedBodyErrors(t *testing.T) {
	over := oversizedBody()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(over)
	}))
	defer ts.Close()

	rec := httptest.NewRecorder()
	req := &Request{
		Ctx:      context.Background(),
		Client:   ts.Client(),
		Config:   &providers.ProviderConfig{BaseURL: ts.URL},
		APIKey:   "test-key",
		IsStream: false,
		Body:     []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"ping"}]}`),
	}
	err := ForwardCodebuddyCN(rec, req)
	if err == nil {
		t.Fatal("oversized codebuddy non-stream body: want error, got nil (silently truncated)")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want it to name the cap", err)
	}
}

func TestAutoclawNonStreamOversizedBodyErrors(t *testing.T) {
	oauth.ResetRefreshCache()
	over := oversizedBody()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/userapi/v1/refresh" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"access_token":"at-2","refresh_token":"rt-2"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(over)
	}))
	defer upstream.Close()

	oldBase := autoclawExecutorBaseURL
	autoclawExecutorBaseURL = upstream.URL
	defer func() { autoclawExecutorBaseURL = oldBase }()
	oldRefreshBase := oauth.SetAutoclawBaseURLForTest(upstream.URL)
	defer func() { oauth.SetAutoclawBaseURLForTest(oldRefreshBase) }()

	rec := httptest.NewRecorder()
	err := ForwardAutoclaw(rec, &Request{
		Ctx:       t.Context(),
		Client:    http.DefaultClient,
		Provider:  "autoclaw",
		APIKey:    autoclawTestCredential(),
		Body:      []byte(`{"model":"zai_glm-5.3-flash","stream":false}`),
		IsStream:  false,
		ModelName: "zai_glm-5.3-flash",
		Config:    &providers.ProviderConfig{},
	})
	if err == nil {
		t.Fatal("oversized autoclaw non-stream body: want error, got nil (silently truncated)")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want it to name the cap", err)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("wrote %d truncated bytes to the client", rec.Body.Len())
	}
}

// TestReadUpstreamBodyCapped pins the shared helper: at-cap passes,
// cap+1 errors, and a sniffed head counts toward the cap.
func TestReadUpstreamBodyCapped(t *testing.T) {
	atCap := bytes.Repeat([]byte("x"), int(constants.MaxUpstreamBodyBytes))
	body, err := readUpstreamBodyCapped(bytes.NewReader(atCap))
	if err != nil {
		t.Fatalf("body at cap: %v", err)
	}
	if int64(len(body)) != constants.MaxUpstreamBodyBytes {
		t.Fatalf("body at cap: len = %d", len(body))
	}
	if _, err := readUpstreamBodyCapped(bytes.NewReader(oversizedBody())); err == nil {
		t.Fatal("body cap+1: want error, got nil")
	}
	head := []byte("{\"id\":")
	rest := bytes.Repeat([]byte("x"), int(constants.MaxUpstreamBodyBytes)-len(head)+1)
	if _, err := readUpstreamBodyCappedAfter(head, bytes.NewReader(rest)); err == nil {
		t.Fatal("head+rest cap+1: want error, got nil")
	}
	joined, err := readUpstreamBodyCappedAfter(head, bytes.NewReader(rest[:len(rest)-1]))
	if err != nil {
		t.Fatalf("head+rest at cap: %v", err)
	}
	if int64(len(joined)) != constants.MaxUpstreamBodyBytes || !bytes.HasPrefix(joined, head) {
		t.Fatalf("head+rest at cap: len = %d", len(joined))
	}
}
