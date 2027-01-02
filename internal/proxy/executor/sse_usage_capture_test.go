package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/translator"
)

// stepReader returns at most step bytes per Read, like a socket delivering an
// event in pieces.
type stepReader struct {
	r    io.Reader
	step int
}

func (s stepReader) Read(p []byte) (int, error) {
	return s.r.Read(p[:min(len(p), s.step)])
}

func usageEvent(filler int, eol string) string {
	return "event: response.completed" + eol +
		`data: {"type":"response.completed","response":{"id":"resp_1","instructions":"` + strings.Repeat("x", filler) +
		`","usage":{"input_tokens":5200,"output_tokens":180,"total_tokens":5380,"input_tokens_details":{"cached_tokens":4096}}}}` + eol + eol
}

const deltaEvent = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n"

// TestStreamResponse_PassthroughUsageAcrossReads pins that the token counts of
// a passthrough stream do not depend on how the upstream splits its bytes.
func TestStreamResponse_PassthroughUsageAcrossReads(t *testing.T) {
	bodies := []struct{ name, body string }{
		{"larger than one read", deltaEvent + usageEvent(9000, "\n") + "data: [DONE]\n\n"},
		{"small event", deltaEvent + usageEvent(0, "\n")},
		{"CRLF line endings", usageEvent(9000, "\r\n")},
		{"unterminated last event", deltaEvent + strings.TrimRight(usageEvent(9000, "\n"), "\n")},
		{"after an oversized event", "data: {\"x\":\"" + strings.Repeat("y", maxUsageFrame+10) + "\"}\n\n" + usageEvent(0, "\n")},
	}
	for _, tt := range bodies {
		for _, step := range []int{1, 7, 100, 4096} {
			if step < 100 && len(tt.body) > maxUsageFrame {
				continue // a byte at a time through a 1 MiB event only costs time
			}
			t.Run(fmt.Sprintf("%s in %d byte reads", tt.name, step), func(t *testing.T) {
				ctx := translator.WithUsageCapture(context.Background())
				rec := httptest.NewRecorder()
				var relayed bytes.Buffer

				if err := sseStream(sseStreamOpts{
					W: rec, Upstream: stepReader{strings.NewReader(tt.body), step},
					StartTime: time.Now(), Buf: &relayed, Ctx: ctx,
				}); err != nil {
					t.Fatalf("sseStream: %v", err)
				}

				if !strings.Contains(relayed.String(), "resp_1") {
					t.Fatal("the terminal event was not relayed")
				}
				usage := translator.GetAndClearUsage(ctx)
				if usage == nil {
					t.Fatal("expected usage to be recorded, got nil")
				}
				if usage.PromptTokens != 5200 || usage.CompletionTokens != 180 || usage.GetCachedTokens() != 4096 {
					t.Errorf("usage = %d/%d cached %d, want 5200/180 cached 4096",
						usage.PromptTokens, usage.CompletionTokens, usage.GetCachedTokens())
				}
			})
		}
	}
}

// TestSSEUsageCapture_BoundsPending pins that an event which never ends cannot
// grow the held-back tail without limit.
func TestSSEUsageCapture_BoundsPending(t *testing.T) {
	c := sseUsageCapture{ctx: translator.WithUsageCapture(context.Background())}
	chunk := bytes.Repeat([]byte("x"), 4096)
	for range 3 * maxUsageFrame / len(chunk) {
		c.feed(chunk)
		if len(c.pending) > maxUsageFrame {
			t.Fatalf("pending grew to %d bytes, limit %d", len(c.pending), maxUsageFrame)
		}
	}
}

// TestSSEUsageCapture_MaxEventFollowedByDone pins that a valid event just under
// maxUsageFrame is still recorded when the final read also carries [DONE].
func TestSSEUsageCapture_MaxEventFollowedByDone(t *testing.T) {
	bodySuffix := "data: [DONE]\n\n"
	filler := maxUsageFrame
	var event string
	for {
		event = usageEvent(filler, "\n")
		if len(event) <= maxUsageFrame {
			if len(event)+len(bodySuffix) > maxUsageFrame {
				break
			}
			filler += maxUsageFrame - len(event) + 1
			continue
		}
		filler -= len(event) - maxUsageFrame + 1
	}
	body := event + bodySuffix

	ctx := translator.WithUsageCapture(context.Background())
	rec := httptest.NewRecorder()
	if err := sseStream(sseStreamOpts{
		W: rec, Upstream: stepReader{strings.NewReader(body), 4096},
		StartTime: time.Now(), Ctx: ctx,
	}); err != nil {
		t.Fatalf("sseStream: %v", err)
	}
	usage := translator.GetAndClearUsage(ctx)
	if usage == nil {
		t.Fatal("expected usage to be recorded, got nil")
	}
	if usage.PromptTokens != 5200 || usage.CompletionTokens != 180 || usage.GetCachedTokens() != 4096 {
		t.Errorf("usage = %d/%d cached %d, want 5200/180 cached 4096",
			usage.PromptTokens, usage.CompletionTokens, usage.GetCachedTokens())
	}
}
