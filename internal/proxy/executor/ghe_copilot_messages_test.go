package executor

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/translator"
)

func gheMessagesStreamFixture(terminator string) string {
	return strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":11,"output_tokens":1}}}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
		"",
		terminator,
		"",
	}, "\n")
}

// Both terminators end the upstream stream, so neither may be reported as a
// truncated stream, and the usage seen before it must still be recorded.
func TestGHENativeMessagesStreamTerminates(t *testing.T) {
	cases := map[string]string{
		"message_stop": "event: message_stop\ndata: {\"type\":\"message_stop\"}",
		"done":         "data: [DONE]",
	}
	for name, terminator := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := translator.WithUsageCapture(context.Background())
			req := &Request{Ctx: ctx, IsStream: true, ClaudeClient: true}
			rec := httptest.NewRecorder()
			if err := gheNativeMessagesStream(rec, req, strings.NewReader(gheMessagesStreamFixture(terminator))); err != nil {
				t.Fatalf("stream ended with %s returned error: %v", name, err)
			}
			usage := translator.GetAndClearUsage(ctx)
			if usage == nil || usage.PromptTokens != 11 || usage.CompletionTokens != 4 {
				t.Fatalf("usage not recorded: %+v", usage)
			}
		})
	}
}
