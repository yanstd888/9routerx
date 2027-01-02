package chat

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/guardrails"
	"github.com/yanstd888/9routerx/internal/translator"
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

// The Responses bridge must not reparse a body whose usage was already
// normalized by the Gemini translator: that would subtract reasoning twice.
func TestGeminiNonStreamResponsesBridgeKeepsTranslatedUsage(t *testing.T) {
	ctx := translator.WithResponsesBridge(translator.WithUsageCapture(context.Background()))
	h := &ChatHandler{}
	rec := httptest.NewRecorder()
	body := `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":100,"candidatesTokenDetails":{"reasoningTokens":40}}}`

	if err := h.handleGeminiNonStream(ctx, rec, strings.NewReader(body), false, nil); err != nil {
		t.Fatalf("handleGeminiNonStream() error = %v", err)
	}
	usage := translator.GetAndClearUsage(ctx)
	if usage == nil || usage.CompletionTokens != 100 || usage.ReasoningTokens() != 40 {
		t.Fatalf("recorded usage = %+v, want completion 100 + reasoning 40", usage)
	}
}
