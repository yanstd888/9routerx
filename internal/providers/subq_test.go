// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"slices"
	"testing"
)

func TestSubqProvider_Registered(t *testing.T) {
	cfg, ok := KnownProviders["subq"]
	if !ok {
		t.Fatal("subq missing from KnownProviders")
	}
	if cfg.BaseURL != "https://api.subq.ai/v1/chat/completions" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.AuthHeader != "Authorization" || cfg.AuthScheme != "bearer" {
		t.Errorf("auth = %s/%s, want Authorization/bearer", cfg.AuthHeader, cfg.AuthScheme)
	}
	if got := ModelsListURL("subq"); got != "https://api.subq.ai/v1/models" {
		t.Errorf("ModelsListURL = %q", got)
	}

	meta, ok := ProviderRegistry["subq"]
	if !ok {
		t.Fatal("subq missing from ProviderRegistry")
	}
	if meta.Name != "SubQ" || meta.Alias != "subq" || meta.Category != CategoryAPIKey || meta.AuthType != "apikey" {
		t.Errorf("meta = %+v", meta)
	}
	if !slices.Contains(meta.ServiceKinds, "llm") {
		t.Errorf("ServiceKinds = %v, want llm", meta.ServiceKinds)
	}
	if meta.Notice == nil || meta.Notice.APIKeyURL != "https://console.subq.ai" {
		t.Errorf("Notice = %+v", meta.Notice)
	}
	if meta.ModelsFetcher != nil {
		t.Errorf("ModelsFetcher = %+v, want nil (suggested-model endpoint does not support type=openai)", meta.ModelsFetcher)
	}
	if ResolveAlias("subq") != "subq" {
		t.Errorf("alias subq -> %q", ResolveAlias("subq"))
	}
	if !slices.Contains(ProviderModels["subq"], "subq-savant-1.4") {
		t.Errorf("built-in models = %v, want subq-savant-1.4", ProviderModels["subq"])
	}
	if !slices.Contains(ProviderModels["subq"], "subq-savant-latest") {
		t.Errorf("built-in models = %v, want subq-savant-latest", ProviderModels["subq"])
	}
	// Snap is a decision model on /v1/systemone, never a chat seat.
	for _, id := range ProviderModels["subq"] {
		if len(id) >= 9 && id[:9] == "subq-snap" {
			t.Errorf("chat catalog carries decision model %q", id)
		}
	}
}

func TestSubqCapabilities(t *testing.T) {
	for _, model := range []string{"subq-savant-1.4", "subq-savant-latest"} {
		caps := GetCapabilitiesForModel("subq", model)
		if !caps.Vision || !caps.Tools || !caps.Reasoning {
			t.Errorf("%s caps = %+v, want vision+tools+reasoning", model, caps)
		}
		if caps.ContextWindow != 4194304 {
			t.Errorf("%s ContextWindow = %d, want 4194304", model, caps.ContextWindow)
		}
		if detail := GetCapabilitiesDetailForModel("subq", model); detail.MaxOutput != 4194304 {
			t.Errorf("%s detail MaxOutput = %d, want shared-window 4194304 (not generic 4096)", model, detail.MaxOutput)
		}
		if caps.CanDisableThinking() {
			t.Errorf("%s thinking must not be disableable (always on upstream)", model)
		}
		if !caps.ThinkingEffortSupported {
			t.Errorf("%s ThinkingEffortSupported = false", model)
		}
		if got := GetThinkingLevels("subq", model); !slices.Equal(got, []string{"low", "high", "max"}) {
			t.Errorf("%s thinking levels = %v, want [low high max]", model, got)
		}
	}
}

func TestFilterSubqChatModels(t *testing.T) {
	in := []any{
		map[string]any{"id": "subq-savant-1.4"},
		map[string]any{"id": "subq-snap-1.3"},
		map[string]any{"id": "subq-savant-latest"},
		map[string]any{"id": "subq-savant-1.4"},
		"not-a-model",
	}
	out := FilterSubqChatModels(in)
	var ids []string
	for _, m := range out {
		ids = append(ids, m.(map[string]any)["id"].(string))
	}
	want := []string{"subq-savant-1.4", "subq-savant-latest"}
	if !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}
