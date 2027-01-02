package executor

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/translator"
)

const gheIncompleteFixture = `event: response.created
data: {"type":"response.created","response":{"id":"resp-1","status":"in_progress","output":[]}}

event: response.incomplete
data: {"type":"response.incomplete","response":{"id":"resp-1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}}

`

// response.incomplete is a normal end of turn: the upstream truncated at
// max_output_tokens or a content filter. Treating only response.completed as
// terminal turned that successful turn into a 502 and dropped its usage.
func TestGHENativeResponsesStreamAcceptsIncomplete(t *testing.T) {
	ctx := translator.WithUsageCapture(t.Context())
	req := &Request{Ctx: ctx, IsStream: true}
	rec := httptest.NewRecorder()
	if err := gheNativeResponsesStream(rec, req, strings.NewReader(gheIncompleteFixture)); err != nil {
		t.Fatalf("response.incomplete ended the stream with error: %v", err)
	}
	if !strings.Contains(rec.Body.String(), `"type":"response.incomplete"`) {
		t.Errorf("terminal event not forwarded: %s", rec.Body.String())
	}
	usage := translator.GetAndClearUsage(ctx)
	if usage == nil || usage.PromptTokens != 7 || usage.CompletionTokens != 3 {
		t.Fatalf("usage = %+v, want 7 prompt / 3 completion", usage)
	}
}

// A stream that dies without any terminal event must still fail loudly; the
// fix above only accepts the two real terminal types.
func TestGHENativeResponsesStreamRejectsMissingTerminal(t *testing.T) {
	upstream := `event: response.created
data: {"type":"response.created","response":{"id":"resp-1","status":"in_progress","output":[]}}

`
	req := &Request{Ctx: t.Context(), IsStream: true}
	rec := httptest.NewRecorder()
	if err := gheNativeResponsesStream(rec, req, strings.NewReader(upstream)); err == nil {
		t.Fatal("stream without a terminal event returned nil error")
	}
}
