// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/providers"
)

// TestBedrockStreamBodyReadableAfterForwardBedrockReturns pins that the response body
// stays readable once ForwardBedrock has returned. A request-scoped timeout cancelled
// on return would kill the stream the caller is still consuming.
func TestBedrockStreamBodyReadableAfterForwardBedrockReturns(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "first chunk")
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		_, _ = io.WriteString(w, "second chunk")
	}))
	defer upstream.Close()

	cfg := &providers.ProviderConfig{BaseURL: upstream.URL}
	psd := map[string]any{"accessKeyId": "AKIAEXAMPLE", "region": "us-east-1"}
	body := []byte(`{"model":"us.anthropic.claude-sonnet-5","max_tokens":8,` +
		`"messages":[{"role":"user","content":"hi"}]}`)

	resp, err := ForwardBedrock(context.Background(), upstream.Client(), cfg,
		"bedrock", "wJalrXUtnFEMI-secret", body, true, psd)
	if err != nil {
		t.Fatalf("ForwardBedrock: %v", err)
	}
	defer resp.Body.Close()

	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read stream body after ForwardBedrock returned: %v (read %q)", err, got)
	}
	if string(got) != "first chunksecond chunk" {
		t.Errorf("stream body = %q, want both chunks", got)
	}
}
