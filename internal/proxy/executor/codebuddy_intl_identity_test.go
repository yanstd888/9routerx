// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"testing"

	"9routerx/proxy/internal/providers"
)

// TestCodebuddyIntlIdentityUnified pins A1: every intl surface emits the same
// version string, sourced from the single providers.CodebuddyIntlVersion
// constant. Mutation test — change any surface's literal to drift and this
// fails; fix it back to read the constant and it passes again.
func TestCodebuddyIntlIdentityUnified(t *testing.T) {
	wantUA := "CLI/" + providers.CodebuddyIntlVersion + " CodeBuddy/" + providers.CodebuddyIntlVersion

	// Surface 1: chat lane (codebuddyHeaders intl branch)
	intlReq := &Request{
		Provider: "codebuddy-intl",
		Body:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	}
	intlCfg := &providers.ProviderConfig{BaseURL: "https://www.codebuddy.ai/v2/chat/completions"}
	chatH := codebuddyHeaders(intlReq, intlCfg, intlReq.Body)
	if chatH["User-Agent"] != wantUA {
		t.Errorf("chat lane UA = %q, want %q", chatH["User-Agent"], wantUA)
	}
	if chatH["X-IDE-Version"] != providers.CodebuddyIntlVersion {
		t.Errorf("chat lane X-IDE-Version = %q, want %q", chatH["X-IDE-Version"], providers.CodebuddyIntlVersion)
	}
	if chatH["X-IDE-Type"] != "CLI" || chatH["X-IDE-Name"] != "CLI" {
		t.Errorf("chat lane X-IDE-Type/Name = %q/%q, want CLI/CLI", chatH["X-IDE-Type"], chatH["X-IDE-Name"])
	}

	// Surface 2: registry entry (providers.KnownProviders)
	reg := providers.KnownProviders["codebuddy-intl"]
	if reg.StaticHeaders["User-Agent"] != wantUA {
		t.Errorf("registry UA = %q, want %q", reg.StaticHeaders["User-Agent"], wantUA)
	}
	if reg.StaticHeaders["X-IDE-Version"] != providers.CodebuddyIntlVersion {
		t.Errorf("registry X-IDE-Version = %q, want %q", reg.StaticHeaders["X-IDE-Version"], providers.CodebuddyIntlVersion)
	}

	// Mutation guard: the version literal must come from the constant, not be
	// re-hardcoded. Change any surface to a different literal and these
	// comparisons go red.
	if providers.CodebuddyIntlVersion == codebuddyCLIVersion {
		t.Errorf("intl version (%q) must differ from CN version (%q)", providers.CodebuddyIntlVersion, codebuddyCLIVersion)
	}
}

// TestCodebuddyIntlAgentHeaders pins the two missing agent headers on the intl
// chat lane: X-Agent-Type=main (purpose=conversation → main) and
// X-Agent-Runtime=other (hosted SaaS agent, not local).
func TestCodebuddyIntlAgentHeaders(t *testing.T) {
	intlReq := &Request{
		Provider: "codebuddy-intl",
		Body:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	}
	intlCfg := &providers.ProviderConfig{BaseURL: "https://www.codebuddy.ai/v2/chat/completions"}
	h := codebuddyHeaders(intlReq, intlCfg, intlReq.Body)
	if h["X-Agent-Type"] != "main" {
		t.Errorf("X-Agent-Type = %q, want main", h["X-Agent-Type"])
	}
	if h["X-Agent-Runtime"] != "other" {
		t.Errorf("X-Agent-Runtime = %q, want other", h["X-Agent-Runtime"])
	}
}

// TestCodebuddyCNIdentityUntouched pins that the CN lane keeps its own
// version (codebuddyCLIVersion = 2.133.1) and does NOT pick up the intl bump.
func TestCodebuddyCNIdentityUntouched(t *testing.T) {
	cnReq := &Request{
		Provider: "codebuddy-cn",
		Body:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	}
	cnCfg := &providers.ProviderConfig{BaseURL: "https://copilot.tencent.com/v2/chat/completions"}
	h := codebuddyHeaders(cnReq, cnCfg, cnReq.Body)
	wantCN := "CLI/" + codebuddyCLIVersion + " CodeBuddy/" + codebuddyCLIVersion
	if h["User-Agent"] != wantCN {
		t.Errorf("CN UA = %q, want %q (must stay on CN constant)", h["User-Agent"], wantCN)
	}
	if h["X-Agent-Type"] == "main" {
		t.Error("CN lane must not gain X-Agent-Type=main (intl-only)")
	}
}
