// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/providers"
)

func capturedLogText() string {
	var b strings.Builder
	for _, e := range log.ConsoleEntries() {
		b.WriteString(e.Line)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestWriteModelAccessErrorHidesDetail(t *testing.T) {
	log.ClearConsoleLogs()
	t.Cleanup(log.ClearConsoleLogs)

	const detail = `sqlite: open C:\secret\keys.db: access denied`
	rec := httptest.NewRecorder()
	writeModelAccessError(rec, errors.New(detail))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (wire contract)", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "invalid model") {
		t.Errorf("body = %q, want the generic message", body)
	}
	if strings.Contains(body, "sqlite") || strings.Contains(body, "secret") {
		t.Errorf("body = %q leaks the internal error", body)
	}
	if !strings.Contains(capturedLogText(), detail) {
		t.Errorf("log = %q, want the original error detail", capturedLogText())
	}
}

// TestForwardMultimodalHidesUpstreamURL drives a real transport failure: the
// *url.Error Go returns embeds the upstream URL, which must stay in the log.
func TestForwardMultimodalHidesUpstreamURL(t *testing.T) {
	log.ClearConsoleLogs()
	t.Cleanup(log.ClearConsoleLogs)

	h := &ChatHandler{Client: &http.Client{}}
	ctx := &modelsProviderCtx{
		providerCfg: &providers.ProviderConfig{BaseURL: "http://127.0.0.1:1/v1"},
		apiKey:      "test-key",
		modelInfo:   &ModelInfo{Model: "test-model"},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader("{}"))
	h.forwardMultimodal(rec, req, ctx, "/images/generations", []byte(`{"model":"test-model"}`))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "127.0.0.1") || strings.Contains(body, "upstream error") {
		t.Errorf("body = %q leaks the upstream URL", body)
	}
	if !strings.Contains(body, "upstream request failed") {
		t.Errorf("body = %q, want the generic message", body)
	}
	if !strings.Contains(capturedLogText(), "127.0.0.1") {
		t.Errorf("log = %q, want the upstream URL", capturedLogText())
	}
}
