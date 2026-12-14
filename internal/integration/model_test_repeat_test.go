//go:build integration

// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/db"
	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/handlers/chat"
)

func TestModelTestWithoutEligibleConnectionIsSkipped(t *testing.T) {
	env := newEnv(t)
	for _, kind := range []string{"llm", "embedding", "image", "tts", "stt", "video", "systemone"} {
		t.Run(kind, func(t *testing.T) {
			v := runProbe(t, env, "ds/deepseek-chat", kind)
			if v.OK || !v.Skipped || v.Status != 0 || v.Error != "" || !strings.Contains(v.Note, "not tested:") {
				t.Fatalf("probe without an eligible account = %+v, want an honest skipped result", v)
			}
		})
	}
}

func TestModelTestCooldownStillHonorsStrictAssignment(t *testing.T) {
	env, up := newProviderEnv(t)
	if err := env.Repo.UpdateSettingsRaw(map[string]any{"providerStrategies": map[string]db.ProviderStrategy{
		"deepseek": {StrictModelAssignment: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := env.Repo.LockConnectionRateLimit("conn-deepseek", time.Now().Add(time.Hour), 1, 429, "busy"); err != nil {
		t.Fatal(err)
	}
	v := runProbe(t, env, "ds/deepseek-chat", "")
	if !v.Skipped || v.OK || v.Error != "" || v.Status != 0 || up.Count() != 0 {
		t.Fatalf("unassigned model on cooling account = %+v, upstream calls = %d, want skipped without dispatch", v, up.Count())
	}
}

func TestModelTestTriesEachAssignedAccountOnce(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, JSONResponder(http.StatusTooManyRequests, `{"error":{"message":"quota exhausted"}}`))
	env.AddConnectionWithPriority(t, "assigned", "deepseek", "Assigned", up, "assigned", 1)
	env.AddConnectionWithPriority(t, "unassigned", "deepseek", "Other", up, "other", 2)
	data := fmt.Sprintf(`{"apiKey":"assigned","baseUrl":%q,"assignedModel":"deepseek-chat"}`, up.URL+"/chat/completions")
	if err := env.Repo.UpdateConnectionData("assigned", data); err != nil {
		t.Fatal(err)
	}
	if err := env.Repo.SetProviderStrategy("deepseek", db.ProviderStrategy{RotateStrategy: "none", StrictModelAssignment: true}); err != nil {
		t.Fatal(err)
	}
	v := runProbe(t, env, "ds/deepseek-chat", "")
	if v.Skipped || v.OK || v.Status != http.StatusTooManyRequests || v.ConnectionID != "assigned" || up.Count() != 1 {
		t.Fatalf("assigned account = %+v, upstream calls = %d, want one provider refusal", v, up.Count())
	}
	if req := up.Last(t); req.Model(t) != "deepseek-chat" || req.Header.Get("Authorization") != "Bearer assigned" {
		t.Error("wrong account or model reached upstream")
	}
}

func TestModelTestNodeLimitIsSkipped(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, chatCompletionResponder())
	seedNaraNode(t, env, up, db.ProviderLimits{RPM: 1})
	if v := runProbe(t, env, "nara/glm-5.3", ""); !v.OK || v.Skipped {
		t.Fatalf("first probe = %+v", v)
	}
	v := runProbe(t, env, "nara/glm-5.3", "")
	if !v.Skipped || v.OK || v.Status != 0 || v.Error != "" || v.Note == "" || up.Count() != 1 {
		t.Fatalf("local limit = %+v with %d dispatches, want skipped after one dispatch", v, up.Count())
	}
}

func TestModelTestMediaMissingKeyIsSkipped(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, chatCompletionResponder())
	env.AddConnection(t, "no-key", "deepseek", "No key", up, "")
	for _, kind := range []string{"llm", "embedding", "image", "tts", "stt", "video", "systemone"} {
		t.Run(kind, func(t *testing.T) {
			v := runProbe(t, env, "ds/embed", kind)
			if !v.Skipped || v.OK || v.Error != "" || v.Status != 0 || up.Count() != 0 {
				t.Fatalf("missing key = %+v, upstream calls = %d", v, up.Count())
			}
		})
	}
}

func TestModelTestMediaMissingCredentials(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, chatCompletionResponder())
	for _, provider := range []string{"antigravity", "codex", "elevenlabs", "nvidia"} {
		env.AddConnection(t, provider+"-no-key", provider, "No key", up, "")
	}
	for _, tc := range []struct{ model, kind string }{
		{"ag/gemini-3-pro-image-preview", "image"}, {"ag/gemini-2.5-flash", "stt"},
		{"cx/gpt-image-1", "image"}, {"cx/transcribe", "stt"},
		{"el/scribe_v1", "stt"}, {"nvidia/magpie", "tts"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			v := runProbe(t, env, tc.model, tc.kind)
			if !v.Skipped || v.OK || v.Error != "" || v.Status != 0 || up.Count() != 0 {
				t.Fatalf("missing credentials = %+v, upstream calls = %d", v, up.Count())
			}
		})
	}
}

func TestModelTestRepeatedHealthyModelStaysHealthy(t *testing.T) {
	env, up := newProviderEnv(t)
	chat.SetRetryAttemptCaps(0, 1, 0)
	t.Cleanup(func() { chat.SetRetryAttemptCaps(0, 0, 0) })
	for run := 1; run <= 4; run++ {
		if run == 3 {
			chat.SetRetryAttemptCaps(1, 0, 0)
		}
		v := runProbe(t, env, "ds/f1-repeat-caps", "")
		if !v.OK || v.Skipped || v.Error != "" {
			t.Fatalf("healthy model check %d = %+v, want a fresh pass", run, v)
		}
		if got := up.Count(); got != run {
			t.Errorf("upstream requests after run %d = %d, want %d", run, got, run)
		}
	}
}

func TestModelTestFailureDoesNotPoisonSiblingModel(t *testing.T) {
	env := newEnv(t)
	var failUpstream atomic.Bool
	failUpstream.Store(true)
	up := env.NewUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		if failUpstream.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"deepseek-chat not eligible"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	})
	env.AddConnection(t, "conn-probe-siblings", "deepseek", "DeepSeek siblings", up, "sk-siblings")

	bad := runProbe(t, env, "ds/deepseek-chat", "")
	if bad.OK || bad.Skipped || bad.Blocked || bad.Status != http.StatusServiceUnavailable ||
		!strings.Contains(bad.Error, "deepseek-chat not eligible") || up.Last(t).Model(t) != "deepseek-chat" {
		t.Fatalf("failing model verdict = %+v, want an upstream 503", bad)
	}
	failUpstream.Store(false)
	failedProbeRequests := up.Count()
	healthy := runProbe(t, env, "ds/deepseek-reasoner", "")
	if !healthy.OK || healthy.Skipped || healthy.Error != "" || up.Last(t).Model(t) != "deepseek-reasoner" {
		t.Fatalf("sibling model verdict = %+v, want a pass after the other model's 503", healthy)
	}
	if got := up.Count(); got != failedProbeRequests+1 {
		t.Errorf("upstream requests after sibling check = %d, want %d", got, failedProbeRequests+1)
	}
	if retry := runProbe(t, env, "ds/deepseek-chat", ""); !retry.OK || retry.Skipped || up.Count() != failedProbeRequests+2 {
		t.Fatalf("recovered model = %+v, upstream calls = %d", retry, up.Count())
	}
}

// Give each account one full sweep at first priority. Verify the credential
// AND the model on the wire so a repeated first account cannot pass this test.
func TestModelTestScaleFiftyConnectionsTwentyModels(t *testing.T) {
	const accounts, models, workers = 50, 20, 6
	env := newEnv(t)
	if err := env.Repo.UpdateSettingsRaw(map[string]any{"providerStrategies": map[string]db.ProviderStrategy{
		"deepseek": {RotateStrategy: "none"},
	}}); err != nil {
		t.Fatal(err)
	}
	var active, peak atomic.Int32
	up := env.NewUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(time.Millisecond)
		if r.Header.Get("Authorization") == "Bearer key-17" {
			http.Error(w, "rejected", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(chatCompletionJSON))
	})
	for i := range accounts {
		env.AddConnectionWithPriority(t, fmt.Sprintf("conn-%d", i), "deepseek", "Scale", up, fmt.Sprintf("key-%d", i), accounts+1)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	token := auth.CLIToken()
	for i := range accounts {
		id := fmt.Sprintf("conn-%d", i)
		if err := env.Repo.SetConnectionPriority(id, accounts-i); err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for worker := range workers {
			group.Go(func() {
				for j := worker; j < models && ctx.Err() == nil; j += workers {
					model := fmt.Sprintf("ds/scale-%02d", j)
					v, err := requestScaleProbe(ctx, env, token, model)
					wantOK := i != 17
					if err != nil || v.ConnectionID != id || v.Skipped || v.Blocked || v.OK != wantOK || (v.Error == "") != wantOK || (!wantOK && v.Status != 400) {
						t.Errorf("%s %s: verdict %+v, err %v", id, model, v, err)
					}
				}
			})
		}
		group.Wait()
		if t.Failed() || ctx.Err() != nil {
			t.Fatalf("sweep %d failed, context error = %v", i, ctx.Err())
		}
	}
	if got := up.Count(); got != accounts*models || peak.Load() < 1 || peak.Load() > workers {
		t.Fatalf("requests = %d, peak = %d", got, peak.Load())
	}
	seen := make(map[string]bool, accounts*models)
	up.mu.Lock()
	requests := append([]RecordedRequest(nil), up.requests...)
	up.mu.Unlock()
	for _, req := range requests {
		pair := req.Header.Get("Authorization") + "/" + req.Model(t)
		if seen[pair] {
			t.Fatalf("duplicate upstream account/model %s", pair)
		}
		seen[pair] = true
	}
	for i := range accounts {
		for j := range models {
			if !seen[fmt.Sprintf("Bearer key-%d/scale-%02d", i, j)] {
				t.Fatalf("missing upstream pair %d/%d", i, j)
			}
		}
	}
	t.Logf("%d distinct account/model requests, %d expected failures, peak %d/%d", len(seen), models, peak.Load(), workers)
}

// Env.Post uses t.Fatal, which must not run inside a worker goroutine.
func requestScaleProbe(ctx context.Context, env *Env, token, model string) (probeVerdict, error) {
	var v probeVerdict
	body := strings.NewReader(fmt.Sprintf(`{"model":%q}`, model))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, env.BaseURL+"/api/models/test", body)
	if err != nil {
		return v, fmt.Errorf("build probe: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CLITokenHeader, token)
	resp, err := env.client.Do(req)
	if err != nil {
		return v, fmt.Errorf("post probe: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return v, fmt.Errorf("probe status %d", resp.StatusCode)
	}
	if err := json.UnmarshalRead(resp.Body, &v); err != nil {
		return v, fmt.Errorf("decode probe: %w", err)
	}
	return v, nil
}
