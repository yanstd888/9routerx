// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestProbeDeadlineAfterDispatchIsNotNotAttempted pins finding 171: a probe
// that already reached a provider connection and then hit the context deadline
// must be judged from the response it got, not relabeled "not tested".
// MarkNotAttempted is for a local refusal that kept the probe from a provider;
// once the resolver recorded a connection id, the deadline is a real attempt.
func TestProbeDeadlineAfterDispatchIsNotNotAttempted(t *testing.T) {
	done := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(func() { close(done) })

	repo, cleanup := setupMediaTestDB(t)
	t.Cleanup(cleanup)
	data := `{"apiKey":"test-key","baseUrl":"` + upstream.URL + `"}`
	if err := repo.CreateProviderConnectionFull("conn-timeout", "probe-timeout", "apikey", "timeout", nil, data); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	h := newTestMediaHandler(repo)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/models/test", nil).WithContext(ctx)

	got := h.probeModel(req, "probe-timeout/slow", "")
	t.Logf("probe verdict = %+v", got)
	if got.Skipped || strings.HasPrefix(got.Note, "not tested:") {
		t.Fatalf("a probe that reached a connection was relabeled not-attempted: %+v", got)
	}
	if got.ConnectionID != "conn-timeout" {
		t.Fatalf("ConnectionID = %q, want conn-timeout", got.ConnectionID)
	}
	// The chat lane answers a gateway deadline with 502, not 504: 499 is
	// reserved for an explicit client hangup (isClientCanceled deliberately
	// excludes the probe's own timeout). What matters here is that the
	// provider's failure is reported, not hidden behind a skip.
	if got.Status != http.StatusBadGateway || !strings.Contains(got.Error, "context deadline exceeded") {
		t.Fatalf("deadline verdict = %+v, want the real HTTP 502 with the deadline error", got)
	}
}
