// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"net/http"
	"testing"
)

type countingDoer struct {
	calls int
}

func (d *countingDoer) do(_ context.Context, _, _ string, _ [][2]string, _ []byte) (*http.Response, error) {
	d.calls++
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

// TestClaudeTransportIsMemoized pins that the browser-fingerprint client (and
// its connection pool and cookies) is built once, not once per request.
func TestClaudeTransportIsMemoized(t *testing.T) {
	claudeResetTransport()
	t.Cleanup(claudeResetTransport)

	prevFactory := claudeTransportFactory
	t.Cleanup(func() { claudeTransportFactory = prevFactory })

	built := 0
	doer := &countingDoer{}
	claudeTransportFactory = func() (claudeDoer, error) {
		built++
		return doer, nil
	}

	for i := 0; i < 2; i++ {
		if _, err := claudeWebDo(t.Context(), http.MethodGet, "https://claude.ai/", nil, nil); err != nil {
			t.Fatalf("claudeWebDo: %v", err)
		}
	}
	if built != 1 {
		t.Fatalf("transport factory built %d clients across two calls, want 1", built)
	}
	if doer.calls != 2 {
		t.Fatalf("doer handled %d requests, want 2 (same client not reused)", doer.calls)
	}
}
