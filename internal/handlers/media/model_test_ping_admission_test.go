// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9routerx/proxy/internal/db"
	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/handlers/chat"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/resilience"
)

func TestModelProbeRecheckWhileAccountBusy(t *testing.T) {
	const provider = "probe-recheck"
	const model = provider + "/healthy"
	started := make(chan struct{})
	hold, release := context.WithCancel(t.Context())
	defer release()
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req testModelRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			t.Errorf("read chat request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Model {
		case "busy":
			close(started)
			<-hold.Done()
		case "healthy":
			hits.Add(1)
		case "down":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"provider temporarily unavailable: account concurrency limit","reason":"semaphore"}}`))
			return
		default:
			t.Errorf("unexpected upstream model %q", req.Model)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	t.Cleanup(upstream.Close)
	database, err := db.OpenDatabase(t.TempDir() + "/probe.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.EnsureCoreSchema(database); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(database)
	t.Cleanup(func() { chat.FlushUsageWrites(time.Second) })
	if err := repo.UpdateSettingsRaw(map[string]any{"providerStrategies": map[string]db.ProviderStrategy{provider: {RotateStrategy: "none"}}}); err != nil {
		t.Fatal(err)
	}
	data := `{"apiKey":"test-key","baseUrl":"` + upstream.URL + `"}`
	if err := repo.CreateProviderConnectionFull("conn-recheck", provider, "apikey", "test", nil, data); err != nil {
		t.Fatal(err)
	}
	h := newTestMediaHandler(repo)
	h.ChatH.Resilience.Semaphore = resilience.SemaphoreOptions{MaxConcurrency: 1, Timeout: 10 * time.Millisecond}
	probe := func(name string) testModelResult {
		return h.ProbeModelForHealth(proxy.WithSeatBudget(t.Context(), 100), name)
	}
	if got := probe(model); !got.OK || hits.Load() != 1 {
		t.Fatalf("first check = %+v, hits = %d", got, hits.Load())
	}

	// A different model in the same sweep occupies the only account slot.
	done := make(chan testModelResult, 1)
	go func() { done <- probe(provider + "/busy") }()
	select {
	case <-started:
	case got := <-done:
		t.Fatalf("busy request missed upstream: %+v", got)
	case <-time.After(5 * time.Second):
		t.Fatal("busy request never reached upstream")
	}
	got := probe(model)
	if got.OK || got.Blocked || got.Error != "" || got.Status == http.StatusServiceUnavailable ||
		!strings.Contains(got.Note, "not tested: account concurrency limit") || hits.Load() != 1 {
		t.Errorf("busy re-check = %+v, hits = %d, want untested", got, hits.Load())
	}
	// A second account can still serve the re-check. A real upstream 503
	// on that account must survive a later local refusal on the busy one.
	spare := `{"apiKey":"spare-key","baseUrl":"` + upstream.URL + `"}`
	if err := repo.CreateProviderConnectionFull("spare", provider, "apikey", "spare", nil, spare); err != nil {
		t.Fatal(err)
	}
	if got := probe(model); !got.OK || got.ConnectionID != "spare" || hits.Load() != 2 {
		t.Errorf("re-check with spare account = %+v, hits = %d", got, hits.Load())
	}
	if err := repo.SetConnectionPriority("spare", 0); err != nil {
		t.Fatal(err)
	}
	if got := probe(provider + "/down"); got.OK || got.Status != http.StatusServiceUnavailable || got.Error == "" || got.Note != "" || got.ConnectionID != "spare" {
		t.Errorf("real upstream 503 = %+v, want a failure via spare", got)
	}
	release()
	if busy := <-done; !busy.OK {
		t.Fatalf("busy request failed: %+v", busy)
	}
	if err := repo.SetConnectionStatus("spare", false); err != nil {
		t.Fatal(err)
	}
	if got := probe(model); !got.OK || got.ConnectionID != "conn-recheck" || hits.Load() != 3 {
		t.Errorf("re-check after release = %+v, hits = %d", got, hits.Load())
	}
}
