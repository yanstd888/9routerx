package chat

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/guardrails"
)

// The Gemini-native non-stream lane writes the answer itself, so it has to
// apply the outbound policy before writing: the stream tap is a no-op here.
func TestGeminiNonStreamAppliesOutboundGuardrail(t *testing.T) {
	engine := guardrails.NewEngineWithCustom(nil, guardrails.ActionBlock, []guardrails.CustomPattern{
		{Name: "secret", Regex: "BLOCKME"},
	})
	ctx := guardrails.WithPolicy(context.Background(), &guardrails.Policy{Engine: engine})
	h := &ChatHandler{}
	rec := httptest.NewRecorder()
	body := `{"candidates":[{"content":{"role":"model","parts":[{"text":"BLOCKME"}]},"finishReason":"STOP"}]}`

	err := h.handleGeminiNonStream(ctx, rec, strings.NewReader(body), false, nil)
	if err == nil || !isGuardrailBlock(err) {
		t.Fatalf("handleGeminiNonStream() error = %v, want a guardrail block", err)
	}
	if strings.Contains(rec.Body.String(), "BLOCKME") {
		t.Errorf("blocked answer reached the client: %q", rec.Body.String())
	}
}
