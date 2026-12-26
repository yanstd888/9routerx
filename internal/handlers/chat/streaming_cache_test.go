// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/guardrails"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/semanticcache"
	"github.com/yanstd888/9routerx/internal/translator"
)

// countingFlusher counts flushes and delegates writing to an
// httptest.ResponseRecorder, so the test can assert the replay flushed per
// event while still capturing the bytes written.
type countingFlusher struct {
	rec     *httptest.ResponseRecorder
	flushes int
}

func (f *countingFlusher) Flush() { f.flushes++ }

// TestReplaySSE_FlushesPerEvent proves the aggregated SSE payload is rewritten
// event by event (each flushed before the next), never as one giant chunk — the
// framing some client SDK parsers require.
func TestReplaySSE_FlushesPerEvent(t *testing.T) {
	body := []byte("data: {\"a\":1}\n\ndata: {\"b\":2}\n\ndata: [DONE]\n\n")
	fl := &countingFlusher{rec: httptest.NewRecorder()}
	replaySSE(context.Background(), fl.rec, fl, body)

	got := fl.rec.Body.String()
	for _, ev := range []string{"data: {\"a\":1}", "data: {\"b\":2}", "data: [DONE]"} {
		if !strings.Contains(got, ev) {
			t.Errorf("replayed body missing %q:\n%s", ev, got)
		}
	}
	// One flush per non-empty event, not one for the whole payload.
	if fl.flushes != 3 {
		t.Errorf("flushes = %d, want 3 (one per event)", fl.flushes)
	}
}

// TestReplaySSE_AbortStopsReplay proves a cancelled client context stops the
// replay early — the writer does not keep emitting events the client is no
// longer reading.
func TestReplaySSE_AbortStopsReplay(t *testing.T) {
	body := []byte("data: one\n\ndata: two\n\ndata: three\n\n")
	fl := &countingFlusher{rec: httptest.NewRecorder()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // aborted before the replay starts
	replaySSE(ctx, fl.rec, fl, body)

	if fl.rec.Body.Len() != 0 {
		t.Errorf("aborted replay wrote %q, want nothing", fl.rec.Body.String())
	}
	if fl.flushes != 0 {
		t.Errorf("aborted replay flushed %d times, want 0", fl.flushes)
	}
}

// A stream the outbound policy judged must not be stored: the replay path
// writes the cached bytes without running the tap again, so a blocked answer
// would come back on the next identical request.
func TestStoreStreamCacheSkipsWhenOutboundPolicyActive(t *testing.T) {
	t.Setenv("9ROUTERX_STREAMING_SEMANTIC_CACHE", "1")
	cache := semanticcache.New(semanticcache.Config{Enabled: true}, semanticcache.NewLRUStore(10, time.Minute))
	cache.SetStreamingEnabled(true)
	h := &ChatHandler{SemanticCache: cache}
	req := &translator.OpenAIRequest{Model: "m", Messages: []translator.OpenAIMessage{{Role: "user", Content: "hi"}}}
	ctx := semanticcache.WithCachedRequest(context.Background(), req)

	engine := guardrails.NewEngineWithCustom(nil, guardrails.ActionBlock, []guardrails.CustomPattern{
		{Name: "secret", Regex: "BLOCKME"},
	})
	ctx = guardrails.WithPolicy(ctx, &guardrails.Policy{Engine: engine})

	metrics := &streamMetrics{}
	metrics.ResponseBuf.Write([]byte("data: BLOCKME\n\n"))
	storeStreamCache(ctx, h, metrics, true)

	if _, _, hit := cache.Lookup(ctx, req); hit {
		t.Fatal("a stream judged by an outbound policy was stored and would replay unchecked")
	}
}

// A capture that is only a prefix must never be stored: the replay path serves
// it as a whole answer. Both partial shapes are refused (a stream cut before its
// terminator, a capture truncated at the size cap) while a complete payload is
// still stored, so the negative assertions cannot pass vacuously.
func TestStoreStreamCacheRefusesPartialPayload(t *testing.T) {
	t.Setenv("9ROUTERX_STREAMING_SEMANTIC_CACHE", "1")
	req := &translator.OpenAIRequest{
		Model:    "m",
		Messages: []translator.OpenAIMessage{{Role: "user", Content: "hi"}},
		Stream:   true,
	}
	complete := []byte("data: {\"a\":1}\n\ndata: [DONE]\n\n")
	truncated := bytes.Repeat([]byte("x"), shared.ResponseCaptureMax+1)

	cases := []struct {
		name       string
		body       []byte
		complete   bool
		wantStored bool
	}{
		{"complete", complete, true, true},
		{"unfinished stream", complete, false, false},
		{"capture truncated at cap", truncated, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := semanticcache.New(semanticcache.Config{Enabled: true}, semanticcache.NewLRUStore(10, time.Minute))
			cache.SetStreamingEnabled(true)
			h := &ChatHandler{SemanticCache: cache}
			ctx := semanticcache.WithCachedRequest(context.Background(), req)
			metrics := &streamMetrics{}
			_, _ = metrics.ResponseBuf.Write(tc.body)

			storeStreamCache(ctx, h, metrics, tc.complete)

			if _, _, hit := cache.Lookup(ctx, req); hit != tc.wantStored {
				t.Fatalf("lookup hit = %v, want %v", hit, tc.wantStored)
			}
		})
	}
}
