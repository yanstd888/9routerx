// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamContentPeeker_EmitsContentAndCommits(t *testing.T) {
	rec := httptest.NewRecorder()
	peeker := NewStreamContentPeeker(rec)
	peeker.Header().Set("Content-Type", "text/event-stream")

	// First chunk: empty role block
	_, _ = peeker.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"))
	if rec.Code != http.StatusOK && rec.Body.Len() > 0 {
		t.Fatalf("peeker should not have committed yet")
	}

	// Second chunk: real content
	_, _ = peeker.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"))
	if rec.Body.Len() == 0 {
		t.Fatalf("peeker should have committed once content arrived")
	}

	err := peeker.Finish()
	if err != nil {
		t.Fatalf("unexpected error on finish: %v", err)
	}
}

func TestStreamContentPeeker_ZeroContentReturnsError(t *testing.T) {
	rec := httptest.NewRecorder()
	peeker := NewStreamContentPeeker(rec)

	// Stream that ends with role + finish_reason only (no content)
	_, _ = peeker.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"))
	_, _ = peeker.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
	_, _ = peeker.Write([]byte("data: [DONE]\n\n"))

	err := peeker.Finish()
	if !errors.Is(err, ErrStreamingZeroContent) {
		t.Fatalf("expected ErrStreamingZeroContent, got %v", err)
	}
	if rec.Body.Len() > 0 {
		t.Fatalf("zero-content stream should not have committed any body to underlying recorder")
	}
}

func TestStreamContentPeeker_ReasoningContentCommits(t *testing.T) {
	tests := []struct {
		name         string
		chunks       []string
		expectCommit bool
		expectErr    error
	}{
		{
			name:         "OpenAI reasoning_content commits",
			chunks:       []string{"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking...\"}}]}\n\n"},
			expectCommit: true,
			expectErr:    nil,
		},
		{
			name:         "OpenAI reasoning alias commits",
			chunks:       []string{"data: {\"choices\":[{\"delta\":{\"reasoning\":\"thinking...\"}}]}\n\n"},
			expectCommit: true,
			expectErr:    nil,
		},
		{
			name:         "OpenAI empty reasoning alias does not commit",
			chunks:       []string{"data: {\"choices\":[{\"delta\":{\"reasoning\":\"\"}}]}\n\n", "data: [DONE]\n\n"},
			expectCommit: false,
			expectErr:    ErrStreamingZeroContent,
		},
		{
			name:         "OpenAI empty reasoning_content does not commit",
			chunks:       []string{"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"\"}}]}\n\n", "data: [DONE]\n\n"},
			expectCommit: false,
			expectErr:    ErrStreamingZeroContent,
		},
		{
			name:         "Anthropic thinking_delta commits",
			chunks:       []string{"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"let me think\"}}\n\n"},
			expectCommit: true,
			expectErr:    nil,
		},
		{
			name:         "Anthropic empty thinking_delta does not commit",
			chunks:       []string{"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"\"}}\n\n", "data: [DONE]\n\n"},
			expectCommit: false,
			expectErr:    ErrStreamingZeroContent,
		},
		{
			name:         "Responses reasoning_text.delta commits",
			chunks:       []string{"data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"thinking\"}\n\n"},
			expectCommit: true,
			expectErr:    nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			peeker := NewStreamContentPeeker(rec)
			peeker.Header().Set("Content-Type", "text/event-stream")

			for _, chunk := range tc.chunks {
				_, _ = peeker.Write([]byte(chunk))
			}

			err := peeker.Finish()
			if !errors.Is(err, tc.expectErr) {
				t.Fatalf("expected error %v, got %v", tc.expectErr, err)
			}
			if tc.expectCommit && rec.Body.Len() == 0 {
				t.Fatalf("expected stream to commit and write body, but recorder body is empty")
			}
			if !tc.expectCommit && rec.Body.Len() > 0 {
				t.Fatalf("expected stream not to commit, but got recorder body: %s", rec.Body.String())
			}
		})
	}
}

// TestStreamContentPeeker_SplitInbandErrorFrame pins that a provider-injected
// error frame split across two writes is still reported as an in-band error,
// and that it is withheld before any content was relayed so the caller can
// fall back to the next key or combo member. The raw-write scan in Write
// cannot see the `error` object until the frame is assembled, so writeHeld
// must re-run the same detection on the joined bytes: otherwise the frame
// completes with no text and is dropped as a zero-content turn instead of
// being classified as an upstream error.
func TestStreamContentPeeker_SplitInbandErrorFrame(t *testing.T) {
	frame := []byte(`data: {"error":{"message":"upstream exploded","code":502}}` + "\n\n")
	const split = 20 // lands inside the JSON object, after `"error":{`
	if split >= len(frame) {
		t.Fatalf("fixture is %d bytes, the split needs more than %d", len(frame), split)
	}

	rec := httptest.NewRecorder()
	peeker := NewStreamContentPeeker(rec)
	if _, err := peeker.Write(frame[:split]); err != nil {
		t.Fatalf("first half: %v", err)
	}
	if _, err := peeker.Write(frame[split:]); err != nil {
		t.Fatalf("second half: %v", err)
	}

	err := peeker.Finish()
	if !errors.Is(err, ErrStreamingInbandError) {
		t.Fatalf("expected ErrStreamingInbandError, got %v", err)
	}
	if errors.Is(err, ErrStreamingZeroContent) {
		t.Fatalf("a split in-band error must not be classified as zero content: %v", err)
	}
	if peeker.Committed() {
		t.Fatalf("pre-content in-band error must not commit the stream")
	}
	if got := rec.Body.String(); got != "" {
		t.Errorf("client must not receive an error frame before content\n got: %q", got)
	}
}

// TestStreamContentPeeker_InbandErrorAfterContentIsRelayed pins the other half
// of the contract: once a content delta reached the client the stream cannot be
// un-committed, so the error frame is relayed as-is and Finish returns nil.
func TestStreamContentPeeker_InbandErrorAfterContentIsRelayed(t *testing.T) {
	content := `data: {"choices":[{"delta":{"content":"hello"}}]}` + "\n\n"
	errorFrame := `data: {"error":{"message":"upstream exploded","code":502}}` + "\n\n"

	rec := httptest.NewRecorder()
	peeker := NewStreamContentPeeker(rec)
	if _, err := peeker.Write([]byte(content)); err != nil {
		t.Fatalf("content write: %v", err)
	}
	if !peeker.Committed() {
		t.Fatalf("content write must commit the stream")
	}
	if _, err := peeker.Write([]byte(errorFrame)); err != nil {
		t.Fatalf("error write: %v", err)
	}
	if err := peeker.Finish(); err != nil {
		t.Fatalf("post-content in-band error must not be reported as fallback-able: %v", err)
	}
	if got, want := rec.Body.String(), content+errorFrame; got != want {
		t.Errorf("client body mismatch\n got: %q\nwant: %q", got, want)
	}
}

// TestStreamContentPeeker_BannerHoldIsBounded pins the hold budget on the
// banner-suspect paths: a complete banner-shaped frame was buffered with no
// limit, so a peer that keeps the text banner-shaped could grow the buffer
// without bound.
func TestStreamContentPeeker_BannerHoldIsBounded(t *testing.T) {
	rec := httptest.NewRecorder()
	peeker := NewStreamContentPeeker(rec)

	if _, err := peeker.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"quota exceeded\"}}]}\n\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	padded := "data: {\"choices\":[{\"delta\":{\"content\":\" \"}}],\"pad\":\"" + strings.Repeat("x", 32<<10) + "\"}\n\n"
	peak := 0
	for i := range 100 {
		if _, err := peeker.Write([]byte(padded)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		peak = max(peak, peeker.buf.Len())
	}
	if peak > bannerHoldLimit {
		t.Fatalf("held buffer peaked at %d bytes, past the %d budget", peak, bannerHoldLimit)
	}
}
