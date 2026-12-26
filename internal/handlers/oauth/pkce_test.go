// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlePKCEAuthorize_shapes(t *testing.T) {
	handler := NewOAuthHandler(nil)
	cases := map[string][]string{
		"claude":  {"claude.ai/oauth/authorize", "code_challenge=", "code_challenge_method=S256", "code=true", "9d1c250a"},
		"codex":   {"auth.openai.com/oauth/authorize", "code_challenge=", "originator=codex_cli_rs", "app_EMoamEEZ73f0CkXaXp7hrann"},
		"chatgpt": {"auth.openai.com/api/accounts/authorize", "code_challenge=", "client_id=dynamic_agent_client", "nonce=", "resource=https%3A%2F%2Fapi.openai.com%2Fv1", "chatgpt.tokens.use.direct", "agent_name_hint=9RouterX", "redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback"},
		"xai":     {"auth.x.ai", "code_challenge=", "plan=generic", "referrer=cli-proxy-api"},
		"gitlab":  {"gitlab.com/oauth/authorize", "code_challenge=", "scope=api"},
	}
	for provider, wants := range cases {
		req := httptest.NewRequest("GET", "/api/oauth/pkce/authorize?provider="+provider, nil)
		rec := httptest.NewRecorder()
		handler.HandlePKCEAuthorize(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", provider, rec.Code, rec.Body.String())
		}
		for _, want := range wants {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: response missing %q: %s", provider, want, rec.Body.String())
			}
		}
	}
}

func TestHandlePKCEAuthorize_badProvider(t *testing.T) {
	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("GET", "/api/oauth/pkce/authorize?provider=google", nil)
	rec := httptest.NewRecorder()
	handler.HandlePKCEAuthorize(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestHandlePKCEExchange_variants(t *testing.T) {
	// Claude: JSON exchange body.
	claudeMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("claude: want JSON, got %s", ct)
		}
		w.Write([]byte(`{"access_token":"ca","refresh_token":"cr","expires_in":3600,"scope":"s"}`))
	}))
	defer claudeMock.Close()
	// Codex: form exchange body. The mock returns an id_token carrying the
	// account claims the real endpoint provides; without them the login now
	// fails fast (see validateCodexConnectionData).
	idToken := makeIDToken(t, map[string]any{
		"email": "dev@example.com",
		codexAuthClaimKey: map[string]any{
			"chatgpt_account_id": "acct-1",
		},
	})
	codexMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("codex: want form, got %s", ct)
		}
		w.Write([]byte(`{"access_token":"xa","refresh_token":"xr","expires_in":3600,"id_token":"` + idToken + `"}`))
	}))
	defer codexMock.Close()
	// ChatGPT plan: the callback carries the per-sign-in oaiapp_ client id,
	// the exchange binds the token to the API resource, and the id_token
	// nonce/audience must match what this server issued.
	chatGPTIDToken := makeIDToken(t, map[string]any{
		"iss":   "https://auth.openai.com",
		"aud":   "oaiapp_test",
		"nonce": "nonce-cg",
		"exp":   4102444800,
		"sub":   "sub-1",
		"email": "plan@example.com",
	})
	chatGPTMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("chatgpt: parse form: %v", err)
		}
		if got := r.Form.Get("client_id"); got != "oaiapp_test" {
			t.Errorf("chatgpt: client_id = %q", got)
		}
		if got := r.Form.Get("resource"); got != "https://api.openai.com/v1" {
			t.Errorf("chatgpt: resource = %q", got)
		}
		w.Write([]byte(`{"access_token":"ga","refresh_token":"gr","expires_in":3600,"scope":"openid chatgpt.tokens.use.direct","id_token":"` + chatGPTIDToken + `","earliest_refresh_at":1765000000}`))
	}))
	defer chatGPTMock.Close()

	oldClaude, oldCodex, oldChatGPT := pkceProviders["claude"], pkceProviders["codex"], pkceProviders["chatgpt"]
	pkceProviders["claude"] = &pkceConfig{providers: []string{"claude"}, clientID: "cid", tokenURL: claudeMock.URL, scope: "s", exchangeJSON: true, includeState: true, connPrefix: "claude-", display: "Claude"}
	pkceProviders["codex"] = &pkceConfig{providers: []string{"codex"}, clientID: "cid", tokenURL: codexMock.URL, scope: "s", connPrefix: "cx-", display: "Codex", emailFromIDTok: true}
	pkceProviders["chatgpt"] = &pkceConfig{
		providers: []string{"chatgpt"}, clientID: "dynamic_agent_client", tokenURL: chatGPTMock.URL,
		scope: "s", connPrefix: "cg-", display: "ChatGPT", emailFromIDTok: true,
		dynamicClientID: true, verifyIDToken: true, issuer: "https://auth.openai.com", resource: "https://api.openai.com/v1",
	}
	defer func() {
		pkceProviders["claude"], pkceProviders["codex"], pkceProviders["chatgpt"] = oldClaude, oldCodex, oldChatGPT
	}()
	rememberIssuedPKCE("state-cg", "v", "nonce-cg")

	handler := NewOAuthHandler(nil)
	for _, tc := range []struct{ provider, payload string }{
		{"claude", `{"provider":"claude","code":"c","codeVerifier":"v","state":"s"}`},
		{"codex", `{"provider":"codex","code":"c","codeVerifier":"v"}`},
		{"chatgpt", `{"provider":"chatgpt","code":"c","codeVerifier":"v","state":"state-cg","clientId":"oaiapp_test"}`},
	} {
		req := httptest.NewRequest("POST", "/api/oauth/pkce/exchange", strings.NewReader(tc.payload))
		rec := httptest.NewRecorder()
		handler.HandlePKCEExchange(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", tc.provider, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"status":"authorized"`) {
			t.Errorf("%s: not authorized: %s", tc.provider, rec.Body.String())
		}
	}
}

// RFC 7636 §4.1: a verifier is 43–128 characters from the unreserved set. The
// old randomString(64) could fall back to math/rand, so a verifier could repeat
// and an observer holding the authorization code could redeem it.
func TestPKCECodeVerifier(t *testing.T) {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
	seen := make(map[string]bool)
	for range 8 {
		v, err := pkceCodeVerifier()
		if err != nil {
			t.Fatalf("pkceCodeVerifier: %v", err)
		}
		if len(v) < 43 || len(v) > 128 {
			t.Fatalf("verifier length = %d, want 43..128 (RFC 7636)", len(v))
		}
		if strings.Trim(v, unreserved) != "" {
			t.Fatalf("verifier %q has characters outside the unreserved set", v)
		}
		if seen[v] {
			t.Fatalf("verifier repeated: %q", v)
		}
		seen[v] = true
	}
}
