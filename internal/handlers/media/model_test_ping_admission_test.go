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
	if got.OK || got.Blocked || !got.Skipped || got.Error != "" || got.Status == http.StatusServiceUnavailable ||
		!strings.Contains(got.Note, "not tested: account concurrency limit") || hits.Load() != 1 {
		t.Errorf("busy re-check = %+v, hits = %d, want untested", got, hits.Load())
	}
	// A missing key on an earlier candidate must not turn a busy account
	// into a hard failure when neither account could send the probe.
	priority := 0
	if err := repo.CreateProviderConnectionFull("empty", provider, "apikey", "empty", &priority, `{}`); err != nil {
		t.Fatal(err)
	}
	if got := probe(model); !got.Skipped || got.OK || got.Status != 0 || got.Error != "" || hits.Load() != 1 {
		t.Errorf("missing key then busy account = %+v, hits = %d, want skipped", got, hits.Load())
	}
	if err := repo.SetConnectionStatus("empty", false); err != nil {
		t.Fatal(err)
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

func TestCodexSTTModelProbeSkipsLocalRefusals(t *testing.T) {
	t.Run("a locally unusable account cannot mask the next account", func(t *testing.T) {
		h := newCodexSTTHandler(t)
		priority := 0
		if err := h.Repo.CreateProviderConnectionFull("missing", "codex", "oauth", "missing", &priority, `{"apiKey":"no-account-id"}`); err != nil {
			t.Fatal(err)
		}
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"text":"hello"}`))
		}))
		t.Cleanup(up.Close)
		withCodexSTTUpstream(t, up.URL)
		got := h.probeModel(newProbeRequest(t), "codex/transcribe", "stt")
		if !got.OK || got.Skipped || got.ConnectionID != "conn-cx-stt" {
			t.Fatalf("probe with a spare transcription account = %+v", got)
		}
	})

	t.Run("transcription capacity", func(t *testing.T) {
		h := newCodexSTTHandler(t)
		for range cap(codexSTTSlots) {
			codexSTTSlots <- struct{}{}
		}
		t.Cleanup(func() {
			for range cap(codexSTTSlots) {
				<-codexSTTSlots
			}
		})

		got := h.probeModel(httptest.NewRequest(http.MethodPost, "/api/models/test", nil), "codex/transcribe", "stt")
		if got.OK || !got.Skipped || got.Status != 0 || got.Error != "" || !strings.Contains(got.Note, "capacity reached") {
			t.Fatalf("Codex STT probe under local capacity pressure = %+v, want skipped", got)
		}
	})

	t.Run("audio converter unavailable", func(t *testing.T) {
		h := newCodexSTTHandler(t)
		previous := codexConvertAudio
		codexConvertAudio = func([]byte) ([]byte, error) {
			return nil, codexSTTFailure(http.StatusServiceUnavailable, "ffmpeg is required for transcription")
		}
		t.Cleanup(func() { codexConvertAudio = previous })

		got := h.probeModel(httptest.NewRequest(http.MethodPost, "/api/models/test", nil), "codex/transcribe", "stt")
		if got.OK || !got.Skipped || got.Status != 0 || got.Error != "" || !strings.Contains(got.Note, "ffmpeg is required") {
			t.Fatalf("Codex STT probe without local ffmpeg = %+v, want skipped", got)
		}
	})
}

func TestModelProbeMediaFallback(t *testing.T) {
	t.Run("all image accounts lack entitlement", func(t *testing.T) {
		h := newCodexSTTHandler(t)
		if err := h.Repo.UpdateConnectionData("conn-cx-stt", `{"providerSpecificData":{"chatgptPlanType":"free"}}`); err != nil {
			t.Fatal(err)
		}
		got := h.probeModel(newProbeRequest(t), "codex/gpt-image-1", "image")
		if !got.Skipped || got.OK || got.Error != "" || got.Status != 0 || !strings.Contains(got.Note, "paid ChatGPT plan") {
			t.Fatalf("no eligible image account = %+v, want skipped", got)
		}
	})
	t.Run("transcription refusal before an unusable spare", func(t *testing.T) {
		h := newCodexSTTHandler(t)
		priority := 2
		if err := h.Repo.CreateProviderConnectionFull("missing", "codex", "oauth", "missing", &priority, `{}`); err != nil {
			t.Fatal(err)
		}
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		t.Cleanup(up.Close)
		withCodexSTTUpstream(t, up.URL)
		got := h.probeModel(newProbeRequest(t), "codex/transcribe", "stt")
		if got.Skipped || got.OK || got.Error == "" || got.Status != http.StatusServiceUnavailable || got.ConnectionID != "conn-cx-stt" {
			t.Fatalf("transcription failure = %+v, want a real 503 via conn-cx-stt", got)
		}
	})
	t.Run("speech refusal then recovery", func(t *testing.T) {
		h, repo, _, _, _ := setupNvidiaTTS(t)
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if calls.Add(1) == 1 {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(silentWAV())
		}))
		t.Cleanup(up.Close)
		if err := repo.UpdateConnectionData("conn-nv", `{"apiKey":"test-key","baseUrl":"`+up.URL+`"}`); err != nil {
			t.Fatal(err)
		}
		first := h.probeModel(newProbeRequest(t), "nvidia/magpie", "tts")
		second := h.probeModel(newProbeRequest(t), "nvidia/magpie", "tts")
		if first.Skipped || first.OK || first.Status != http.StatusServiceUnavailable || !strings.Contains(first.Error, "unavailable") ||
			!second.OK || second.Skipped || calls.Load() != 2 {
			t.Fatalf("speech checks = %+v then %+v after %d calls, want 503 then pass", first, second, calls.Load())
		}
	})
}

func TestModelProbeCanceledIsSkipped(t *testing.T) {
	h := newCodexSTTHandler(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := h.ProbeModelForHealth(ctx, "ds/deepseek-chat")
	if got.OK || !got.Skipped || got.Error != "" || got.Status != 0 || !strings.Contains(got.Note, "cancel") {
		t.Fatalf("canceled probe = %+v, want skipped", got)
	}
}
