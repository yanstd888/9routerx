// 9RouterX — gate test: background models.dev sync is opt-in.
package providers

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

type countingTransport struct{ calls atomic.Int32 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return nil, context.DeadlineExceeded
}

// TestCatalogSyncOptInGate pins default OFF: without ROUTERX_CATALOG_SYNC=1
// the background starter loads the disk catalog and never dials models.dev.
func TestCatalogSyncOptInGate(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"true", false},
		{"1", true},
	} {
		t.Setenv(CatalogSyncEnv, tc.env)
		if got := CatalogSyncOptedIn(); got != tc.want {
			t.Errorf("%s=%q: CatalogSyncOptedIn=%v, want %v", CatalogSyncEnv, tc.env, got, tc.want)
		}
	}

	t.Setenv(CatalogSyncEnv, "")
	transport := &countingTransport{}
	client := &http.Client{Transport: transport}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	StartBackgroundCatalogSync(ctx, client, "")
	// The opted-in path waits 30s before its first sync; the gated path
	// must not dial at all, now or after that window would have opened
	// a goroutine. A short settle catches an accidental immediate dial.
	time.Sleep(50 * time.Millisecond)
	if got := transport.calls.Load(); got != 0 {
		t.Fatalf("background catalog sync dialed %d times without opt-in", got)
	}
}
