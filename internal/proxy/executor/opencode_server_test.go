package executor

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/translator"
)

func opencodeServerStatus(t *testing.T, err error) int {
	t.Helper()
	var upstream *proxy.UpstreamError
	if !errors.As(err, &upstream) {
		t.Fatalf("error %v is not an UpstreamError", err)
	}
	return upstream.StatusCode
}

func TestOpenCodeServerHealthGate(t *testing.T) {
	t.Run("v1 health is accepted and no credential is sent", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		rec := httptest.NewRecorder()
		if err := ForwardOpenCodeServer(rec, opencodeServerRequest(f, "big-pickle", false, nil)); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		for _, call := range f.calls("/global/health") {
			if call.header.Get("Authorization") != "" || call.header.Get("x-api-key") != "" {
				t.Fatalf("health request leaked a credential: %v", call.header)
			}
		}
	})
	t.Run("v2 health is rejected with 501", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		f.version = "2.1.0"
		err := ForwardOpenCodeServer(httptest.NewRecorder(), opencodeServerRequest(f, "big-pickle", false, nil))
		if got := opencodeServerStatus(t, err); got != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501", got)
		}
	})
	t.Run("versionless server with v2 provider probe is rejected", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		f.version = ""
		f.probe = http.StatusOK
		err := ForwardOpenCodeServer(httptest.NewRecorder(), opencodeServerRequest(f, "big-pickle", false, nil))
		if got := opencodeServerStatus(t, err); got != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501", got)
		}
		if len(f.calls("/api/provider")) != 1 {
			t.Fatalf("v2 probe calls = %d, want 1", len(f.calls("/api/provider")))
		}
	})
	t.Run("unhealthy server is rejected", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		f.healthy = false
		err := ForwardOpenCodeServer(httptest.NewRecorder(), opencodeServerRequest(f, "big-pickle", false, nil))
		if got := opencodeServerStatus(t, err); got != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", got)
		}
	})
}

func TestOpenCodeServerCatalogAndUnknownModel(t *testing.T) {
	t.Run("bare ids resolve first provider and free cost", func(t *testing.T) {
		models := opencodeServerParseCatalog([]byte(opencodeServerFixtureCatalog))
		if models["big-pickle"].ProviderID != "opencode" {
			t.Fatalf("big-pickle provider = %q, want first provider opencode", models["big-pickle"].ProviderID)
		}
		if !models["big-pickle"].Free || !models["space-bunny-free"].Free {
			t.Fatalf("free cost was not recorded: %+v", models)
		}
	})
	t.Run("catalog is cached for 60s", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		client := f.server.Client()
		if _, err := opencodeServerCatalog(context.Background(), client, f.server.URL); err != nil {
			t.Fatalf("catalog: %v", err)
		}
		f.catalog = []byte(`{"providers":[]}`)
		if _, err := opencodeServerCatalog(context.Background(), client, f.server.URL); err != nil {
			t.Fatalf("cached catalog: %v", err)
		}
		if got := len(f.calls("/config/providers")); got != 1 {
			t.Fatalf("catalog fetches = %d, want 1", got)
		}
	})
	t.Run("seed fallback refreshes cache once after miss", func(t *testing.T) {

		f := newOpenCodeServerFixture(t)
		f.catalog = []byte(`{"providers":[]}`)
		if _, err := opencodeServerCatalog(context.Background(), f.server.Client(), f.server.URL); err != nil {
			t.Fatal(err)
		}
		f.catalog = []byte(`{"providers":[{"id":"fresh","models":{"model-new":{"id":"model-new"}}}]}`)
		resolved, err := opencodeServerResolveModel(context.Background(), f.server.Client(), f.server.URL, "model-new")
		if err != nil {
			t.Fatalf("resolve refreshed model: %v", err)
		}
		if resolved.ProviderID != "fresh" || len(f.calls("/config/providers")) != 2 {
			t.Fatalf("resolved=%+v catalog fetches=%d", resolved, len(f.calls("/config/providers")))
		}
	})

	t.Run("synthetic model is used when id is unknown", func(t *testing.T) {
		f := newOpenCodeServerFixture(t)
		resolved, err := opencodeServerResolveModel(context.Background(), f.server.Client(), f.server.URL, "new-provider/model-new")
		if err != nil {
			t.Fatalf("resolve synthetic model: %v", err)
		}
		if resolved.ID != "model-new" || resolved.ProviderID != "new-provider" {
			t.Fatalf("synthetic model = %+v", resolved)
		}
	})

}

func TestOpenCodeServerEndpointPrecedence(t *testing.T) {
	f := newOpenCodeServerFixture(t)
	req := opencodeServerRequest(f, "big-pickle", false, nil)
	req.ConnData = map[string]any{"opencode_server_url": f.server.URL + "/dashboard"}
	// Dashboard value with a trailing slash must normalize to the bare root.
	if got, err := opencodeServerBaseURL(req); err != nil || got != f.server.URL+"/dashboard" {
		t.Fatalf("dashboard endpoint = %q, %v", got, err)
	}
	t.Setenv("OPENCODE_SERVER_URL", "http://example.invalid:4096")
	if got, err := opencodeServerBaseURL(req); err != nil || got != "http://example.invalid:4096" {
		t.Fatalf("env endpoint = %q, %v", got, err)
	}
	t.Setenv("OPENCODE_SERVER_URL", "")
	req.ConnData = nil
	req.Config.BaseURL = ""
	if got, err := opencodeServerBaseURL(req); err != nil || got != opencodeServerDefaultBase {
		t.Fatalf("default endpoint = %q, %v", got, err)
	}
}

func TestOpenCodeServerBlockingMessage(t *testing.T) {
	f := newOpenCodeServerFixture(t)
	var captured opencodeServerMessageBody
	f.onPrompt = func() {}
	rec := httptest.NewRecorder()
	req := opencodeServerRequest(f, "big-pickle", false, nil)
	if err := ForwardOpenCodeServer(rec, req); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	messageCalls := f.calls("/session/ses_fixture/message")
	if len(messageCalls) != 1 {
		t.Fatalf("message calls = %d, want 1", len(messageCalls))
	}
	if err := json.Unmarshal(messageCalls[0].body, &captured); err != nil {
		t.Fatalf("decode message body: %v", err)
	}
	if captured.Model["providerID"] != "opencode" || captured.Model["modelID"] != "big-pickle" {
		t.Fatalf("model = %+v", captured.Model)
	}
	if captured.System != "Be brief" || len(captured.Tools) != 0 || len(captured.Parts) != 1 {
		t.Fatalf("body = %+v", captured)
	}
	prompt, _ := captured.Parts[0]["text"].(string)
	if !strings.Contains(prompt, "[system]") || !strings.Contains(prompt, "[user]") {
		t.Fatalf("flattened prompt = %q", prompt)
	}
	for _, call := range messageCalls {
		if call.header.Get("Authorization") != "" {
			t.Fatalf("message leaked an Authorization header")
		}
	}
	if len(f.calls("/session/ses_fixture/abort")) != 1 || len(f.calls("/session/ses_fixture")) != 1 {
		t.Fatalf("cleanup was not best-effort completed")
	}
	var answer map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	choices, _ := answer["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("choices = %d", len(choices))
	}
	message, _ := choices[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "Hello" || message["reasoning_content"] != "Thinking" {
		t.Fatalf("message = %+v", message)
	}
	usage, _ := answer["usage"].(map[string]any)
	// The Chat wire keeps completion_tokens reasoning-inclusive; the split
	// lives in completion_tokens_details for internal accounting.
	if usage["prompt_tokens"] != float64(16) || usage["completion_tokens"] != float64(10) {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestOpenCodeServerUsageSplit(t *testing.T) {
	tokens := opencodeServerTokenCounts{Input: 12, Output: 7, Reasoning: 3}
	tokens.Cache.Read = 4

	internal := tokens.internalUsage()
	if internal == nil || internal.PromptTokens != 16 || internal.CompletionTokens != 7 || internal.ReasoningTokens() != 3 {
		t.Fatalf("internal usage = %+v", internal)
	}
	wire := tokens.chatUsage()
	if wire == nil || wire.PromptTokens != 16 || wire.CompletionTokens != 10 || wire.ReasoningTokens() != 3 {
		t.Fatalf("wire usage = %+v", wire)
	}
}

func TestOpenCodeServerResponsesKeepsInternalUsage(t *testing.T) {
	ctx := translator.WithClientFormat(translator.WithResponsesBridge(translator.WithUsageCapture(context.Background())), translator.ClientFormatResponses)
	result := opencodeServerMessageResponse{Info: opencodeServerMessageInfo{ID: "msg", Tokens: opencodeServerTokenCounts{Input: 12, Output: 7, Reasoning: 3}}}
	result.Info.Tokens.Cache.Read = 4
	rec := httptest.NewRecorder()

	if err := opencodeServerAnswer(ctx, rec, &Request{Ctx: ctx}, result, "big-pickle"); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"object":"response"`) || !strings.Contains(body, `"output_tokens":10`) {
		t.Fatalf("Responses conversion did not run: %s", body)
	}
	usage := translator.GetAndClearUsage(ctx)
	if usage == nil || usage.CompletionTokens != 7 || usage.ReasoningTokens() != 3 {
		t.Fatalf("recorded usage = %+v, want completion 7 + reasoning 3", usage)
	}
}

func TestOpenCodeServerStreamUsageCaptured(t *testing.T) {
	for name, format := range map[string]translator.ClientFormat{"chat": translator.ClientFormatChat, "responses": translator.ClientFormatResponses} {
		t.Run(name, func(t *testing.T) {
			ctx := translator.WithClientFormat(translator.WithUsageCapture(context.Background()), format)
			writer := proxy.NewHeartbeatWriter(ctx, httptest.NewRecorder(), 0)
			defer writer.Close()
			state := &opencodeServerStreamState{ctx: ctx, writer: writer, id: "ocs-test", model: "big-pickle"}
			if format == translator.ClientFormatResponses {
				state.responses = &opencodeServerResponses{state: translator.InitResponsesState("big-pickle", true)}
			}
			if err := state.usage(opencodeServerTokenCounts{Input: 12, Output: 7, Reasoning: 3}); err != nil {
				t.Fatalf("usage: %v", err)
			}
			usage := translator.GetAndClearUsage(ctx)
			if usage == nil || usage.CompletionTokens != 7 || usage.ReasoningTokens() != 3 {
				t.Fatalf("recorded usage = %+v, want completion 7 + reasoning 3", usage)
			}
		})
	}
}

func TestOpenCodeServerCatalogLockDoesNotBlockCachedReads(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startedOnce.Do(func() { close(started) })
		<-release
		_, _ = w.Write([]byte(`{"providers":[]}`))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(unblock)

	cachedBase := "http://cached.invalid"
	cached := map[string]opencodeServerModel{"cached-model": {ID: "cached-model", ProviderID: "opencode"}}
	opencodeServerCatalogMu.Lock()
	opencodeServerCatalogs[cachedBase] = &opencodeServerCatalogEntry{at: time.Now(), models: cached}
	opencodeServerCatalogMu.Unlock()
	t.Cleanup(func() {
		opencodeServerCatalogMu.Lock()
		delete(opencodeServerCatalogs, cachedBase)
		delete(opencodeServerCatalogs, server.URL)
		opencodeServerCatalogMu.Unlock()
	})

	fetchDone := make(chan error, 1)
	go func() {
		_, err := opencodeServerCatalog(context.Background(), server.Client(), server.URL)
		fetchDone <- err
	}()
	<-started

	readDone := make(chan map[string]opencodeServerModel, 1)
	go func() {
		models, _ := opencodeServerCatalog(context.Background(), server.Client(), cachedBase)
		readDone <- models
	}()
	select {
	case models := <-readDone:
		if models["cached-model"].ID != "cached-model" {
			t.Fatalf("cached models = %+v", models)
		}
	case <-time.After(2 * time.Second):
		unblock()
		t.Fatal("cached catalog read waited on an in-flight catalog fetch")
	}
	unblock()
	if err := <-fetchDone; err != nil {
		t.Fatalf("catalog fetch: %v", err)
	}
}
