// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/translator"
)

// geminiStream replays a live Gemini-native SSE body as OpenAI chunks.
// Served from here by ForwardOpencodeGo's gemini route; the antigravity path
// streams through the chat handler instead (forwardGeminiNativeRequest),
// which unwraps the {"response": ...} envelope per frame.
func geminiStream(w http.ResponseWriter, upstream io.Reader, ctx context.Context, req *Request) error {
	hw := proxy.NewHeartbeatWriter(ctx, w, 0)
	defer func() { _ = hw.Close() }()
	flusher := proxy.WriteSSEHeaders(hw)
	startTime := time.Time{}
	if req != nil && !req.StartTime.IsZero() {
		startTime = req.StartTime
	}
	state := &translator.GeminiStreamState{SessionID: handlerutil.GetSessionID(ctx)}
	// ScanStream delivers each event's payload with the data: prefix already
	// stripped (an empty keep-alive never reaches the callback), but a raw
	// reader still hands over whole lines, so both shapes are accepted.
	err := proxy.ScanStream(upstream, func(chunk []byte) {
		cs := strings.TrimSpace(string(chunk))
		if cs == "" || cs == "[DONE]" || cs == "data: [DONE]" {
			return
		}
		body := chunk
		if strings.HasPrefix(cs, "data:") {
			body = []byte(strings.TrimSpace(strings.TrimPrefix(cs, "data:")))
		}
		oc, err := translator.TranslateGeminiChunkToOpenAI(body, state)
		if err != nil || oc == nil {
			return
		}
		if startTime.IsZero() {
			startTime = time.Now()
		}
		if req != nil && req.TTFT != nil && *req.TTFT == 0 {
			*req.TTFT = time.Since(startTime).Milliseconds()
		}
		if req != nil && req.ResponseBuf != nil {
			_, _ = req.ResponseBuf.Write(oc)
		}
		_, _ = hw.Write(oc)
		_, _ = hw.Write([]byte("\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	})
	// Gemini-native SSE has no [DONE], but the OpenAI client reads until one,
	// so a cleanly finished stream still owes the client its terminal.
	if err == nil {
		_, _ = hw.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}
	return err
}

func geminiNonStream(ctx context.Context, w http.ResponseWriter, upstream io.Reader) error {
	body, err := io.ReadAll(io.LimitReader(upstream, constants.MaxUpstreamBodyBytes))
	if err != nil {
		return err
	}
	// A provider that answers 200 with its own error envelope must reach the
	// fallback layer as a failure carrying the provider's reason, not as an
	// empty completion (an unusable body is the only thing this lane can
	// report, and the message is what makes it diagnosable).
	if err := proxy.InbandErrorFailure(body); err != nil {
		return err
	}
	// The shared converter is the one the streaming lane and every other
	// Gemini lane use, so finishReason rides geminiFinishToOpenAI and tool
	// calls survive the hop instead of being dropped as blank text.
	converted, _, err := translator.TranslateGeminiResponseToOpenAI(body)
	if err != nil {
		return proxy.UpstreamFailure(http.StatusBadGateway,
			"upstream returned an unusable Gemini response with status 200: "+err.Error())
	}
	// Same gate jsonResponse and handleJSONResponse run: an empty, unparseable
	// or answer-less 200 body becomes the 502 the combo loop rotates on, so
	// this lane no longer writes a 200 the client reads as an empty answer.
	if err := proxy.EmptyUpstreamError(converted); err != nil && !proxy.EmptyCompletionAllowed(ctx) {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(converted)
	return nil
}
