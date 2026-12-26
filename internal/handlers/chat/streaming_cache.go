// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"net/http"
	"os"

	"github.com/yanstd888/9routerx/internal/semanticcache"
)

// StreamingSemanticCacheEnabled reports whether a cache HIT on a STREAM request
// is served (A13). Default OFF: unset keeps the streaming lane rejecting cache
// lookups/stores outright — the historical byte-identical behaviour.
func StreamingSemanticCacheEnabled() bool {
	return os.Getenv("9ROUTERX_STREAMING_SEMANTIC_CACHE") == "1"
}

// storeStreamCache persists the aggregated SSE payload of a completed stream so
// a later identical stream request can be replayed from cache. It is a no-op
// unless the streaming knob is on, the semantic cache is armed, and the request
// is still on the context — so an unconfigured gateway stores nothing, exactly
// as before.
//
// complete must be true only when the stream reached its terminator. A stream
// cut short (client abort, upstream close, size cap) leaves a prefix in the
// capture; persisting it would replay a truncated answer as a whole one.
func storeStreamCache(ctx context.Context, h *ChatHandler, metrics *streamMetrics, complete bool) {
	if h == nil || h.SemanticCache == nil || !StreamingSemanticCacheEnabled() {
		return
	}
	if metrics == nil || metrics.ResponseBuf.Len() == 0 {
		return
	}
	if !complete || metrics.ResponseBuf.Truncated() {
		return
	}
	if h.outboundPolicyActive(ctx) {
		// The outbound tap judges this stream as it is written; a cached copy
		// would be replayed later without it.
		return
	}
	cachedReq := semanticcache.CachedRequestFromContext(ctx)
	if cachedReq == nil {
		return
	}
	// Store marks the request as a stream so it lands in the streaming lane.
	cachedReq.Stream = true
	_ = h.SemanticCache.Store(ctx, cachedReq, metrics.ResponseBuf.Bytes(), "text/event-stream")
}

// replaySSE rewrites an aggregated SSE payload to the client one event at a
// time, flushing after each. Some client SDKs assume events flow rather than
// arriving as one giant chunk, and a single write can trip their parser
// timeouts, so the replay honours the framing the provider used. The loop
// checks the caller's context between events, so a client abort stops the
// replay at the next scheduled event boundary rather than racing ahead.
func replaySSE(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, body []byte) {
	for _, event := range bytes.Split(body, []byte("\n\n")) {
		if ctx.Err() != nil {
			return
		}
		if len(bytes.TrimSpace(event)) == 0 {
			continue
		}
		_, _ = w.Write(append(append([]byte{}, event...), '\n', '\n'))
		if flusher != nil {
			flusher.Flush()
		}
	}
}
