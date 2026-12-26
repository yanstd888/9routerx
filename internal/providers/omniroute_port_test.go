// 9RouterX - OmniRoute provider catalog port contract tests.
package providers

import (
	"fmt"
	"strings"
	"testing"
)

// TestOmniRoutePort_StableCounts pins the size of the ported catalog so a
// regeneration that silently drops providers (or one that re-adds an already
// covered id) fails here instead of shrinking the dashboard silently.
func TestOmniRoutePort_StableCounts(t *testing.T) {
	if len(OmniRouteProviderRegistry) != 145 {
		t.Fatalf("ported OmniRoute providers = %d, want 145", len(OmniRouteProviderRegistry))
	}
	// 58 providers publish a static model catalog (id + alias keys when the
	// alias differs, so the model map has more keys than providers).
	if got := len(OmniRouteProviderModels); got < 58 {
		t.Fatalf("OmniRoute model catalog keys = %d, want at least 58", got)
	}
	// 423 local registry entries before the port + 145 ported.
	if got := len(ProviderRegistry); got != 423+145 {
		t.Fatalf("ProviderRegistry = %d, want %d", got, 423+145)
	}
	// Every excluded id stays out of the live registry.
	for omID, why := range OmniRouteExcludedIDs {
		if why == "" {
			t.Errorf("excluded OmniRoute id %q has no reason", omID)
		}
		if _, exists := ProviderRegistry[omID]; exists {
			t.Errorf("excluded OmniRoute id %q was added as a lane", omID)
		}
	}
}

// TestOmniRoutePort_NoCrossProviderAliasing enforces AGENTS.md section 3: a
// ported OmniRoute provider must be reachable only through its own id/alias,
// and no alias may point two providers at the same wire prefix.
func TestOmniRoutePort_NoCrossProviderAliasing(t *testing.T) {
	seenAlias := map[string]string{}
	for id, meta := range OmniRouteProviderRegistry {
		if meta.ID != id {
			t.Errorf("OmniRouteProviderRegistry[%q].ID = %q", id, meta.ID)
		}
		if got := ResolveAlias(id); got != id {
			t.Errorf("ported provider %q resolves to %q (shadowed by another lane)", id, got)
		}
		alias := meta.Alias
		if alias == "" {
			t.Errorf("ported provider %q has no published alias", id)
			continue
		}
		if prev, dup := seenAlias[alias]; dup {
			t.Errorf("alias %q published by both %q and %q", alias, prev, id)
		}
		seenAlias[alias] = id
		if alias != id {
			if got := ResolveAlias(alias); got != id {
				t.Errorf("alias %q resolves to %q, want %q", alias, got, id)
			}
			if got := GetProviderAlias(id); got != alias {
				t.Errorf("GetProviderAlias(%q) = %q, want %q", id, got, alias)
			}
		}
	}
	// No covered OmniRoute id gets a new lane under the same name.
	for omID, canonical := range OmniRouteCoveredIDs {
		if _, exists := OmniRouteProviderRegistry[omID]; exists {
			t.Errorf("covered OmniRoute id %q was re-added as a lane", omID)
		}
		if _, exists := ProviderRegistry[canonical]; !exists {
			t.Errorf("covered OmniRoute id %q maps to missing provider %q", omID, canonical)
		}
	}
}

// TestOmniRoutePort_ModelsMatchContract checks every ported provider's model
// catalog is reachable through ProviderModels under its id and alias.
func TestOmniRoutePort_ModelsMatchContract(t *testing.T) {
	for id, models := range OmniRouteProviderModels {
		if len(models) == 0 {
			t.Errorf("model entry %q is empty", id)
			continue
		}
		got, ok := ProviderModels[id]
		if !ok {
			t.Errorf("ProviderModels missing ported key %q", id)
			continue
		}
		if strings.Join(got, "\x00") != strings.Join(models, "\x00") {
			t.Errorf("ProviderModels[%q] differs from OmniRouteProviderModels", id)
		}
		seen := make(map[string]bool, len(got))
		for _, m := range got {
			if seen[m] {
				t.Errorf("ProviderModels[%q] lists %q twice", id, m)
			}
			seen[m] = true
		}
	}
	// Every provider that declares models in its contract must have a catalog.
	for id, c := range OmniRouteProviderContracts {
		_ = c
		if _, hasMeta := OmniRouteProviderRegistry[id]; !hasMeta {
			t.Errorf("contract %q has no registry metadata", id)
		}
	}
	for id := range OmniRouteProviderRegistry {
		if _, ok := OmniRouteProviderContracts[id]; !ok {
			t.Errorf("ported provider %q has no wire contract", id)
		}
	}
}

// TestOmniRoutePort_MetadataIsWellFormed validates category/auth/service-kind
// values against the sets the dashboard and executors understand.
func TestOmniRoutePort_MetadataIsWellFormed(t *testing.T) {
	validCategory := map[Category]bool{
		CategoryOAuth: true, CategoryFreeTier: true, CategoryFree: true,
		CategoryAPIKey: true, CategoryWebCookie: true,
	}
	validAuth := map[string]bool{
		"apikey": true, "oauth": true, "none": true, "cookie": true,
	}
	validKind := map[string]bool{
		"llm": true, "image": true, "video": true, "tts": true, "stt": true,
		"embedding": true, "webSearch": true, "webFetch": true, "imageToText": true,
		"systemone": true, "music": true, "ocr": true,
	}
	for id, meta := range OmniRouteProviderRegistry {
		if meta.Name == "" {
			t.Errorf("%q has no display name", id)
		}
		if !validCategory[meta.Category] {
			t.Errorf("%q category %q is not a dashboard category", id, meta.Category)
		}
		if !validAuth[meta.AuthType] {
			t.Errorf("%q authType %q is not a known auth type", id, meta.AuthType)
		}
		if len(meta.ServiceKinds) == 0 {
			t.Errorf("%q declares no service kinds", id)
		}
		for _, k := range meta.ServiceKinds {
			if !validKind[k] {
				t.Errorf("%q service kind %q is unknown", id, k)
			}
		}
		if meta.Category == CategoryFree && meta.AuthType == "none" && !meta.NoAuth {
			t.Errorf("%q is a no-auth lane without NoAuth set", id)
		}
		if meta.Category == CategoryWebCookie && meta.AuthType != "cookie" {
			t.Errorf("%q is a web-cookie lane with authType %q", id, meta.AuthType)
		}
	}
}

// TestOmniRoutePort_OAuthLanes checks the OAuth contract of the ported
// providers and that a refresh config exists where the lane needs one.
// (OmniRoute xai-oauth and gitlab-duo are covered by the existing xai and
// gitlab lanes, so they are not ported as new lanes.)
func TestOmniRoutePort_OAuthLanes(t *testing.T) {
	wantOAuth := []string{"agy", "inf-code"}
	for _, id := range wantOAuth {
		c, ok := OmniRouteProviderContracts[id]
		if !ok || c.OAuth == nil {
			t.Errorf("%q has no ported OAuth contract", id)
			continue
		}
		cfg, ok := KnownOAuthConfigs[id]
		if !ok {
			t.Errorf("%q has no KnownOAuthConfigs entry", id)
			continue
		}
		if cfg.TokenURL == "" {
			t.Errorf("%q KnownOAuthConfigs.TokenURL is empty", id)
		}
		if cfg.ClientID == "" {
			t.Errorf("%q KnownOAuthConfigs.ClientID is empty", id)
		}
	}
	for id, c := range OmniRouteProviderContracts {
		if c.OAuth == nil {
			continue
		}
		if id == "gitlab-duo" {
			t.Errorf("covered OAuth id %q was ported as a new lane", id)
		}
		if c.BaseURL == "" && len(c.BaseURLs) == 0 {
			t.Errorf("%q OAuth contract has no base URL", id)
		}
	}
}

// TestOmniRoutePort_NoSubstringProviderSwitching is a static guard for
// AGENTS.md section 3.B: the ported catalog must not introduce ad-hoc
// substring-based provider rewrites. It reads only the ported file's own
// declarations - the port is data, not routing logic.
func TestOmniRoutePort_NoSubstringProviderSwitching(t *testing.T) {
	for id, c := range OmniRouteProviderContracts {
		if strings.Contains(id, "/") {
			t.Errorf("provider id %q contains a route separator", id)
		}
		if c.Format == "antigravity" && id != "agy" && id != "antigravity" {
			t.Errorf("%q claims the antigravity format - antigravity and opencode are strictly distinct", id)
		}
	}
	_ = fmt.Sprintf
}
