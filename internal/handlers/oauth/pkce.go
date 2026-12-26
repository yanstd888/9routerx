// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// pkceConfig describes a standard OAuth2 authorization_code+PKCE provider.
// Mirrors the upstream 9router provider modules (src/lib/oauth/providers/*).
type pkceConfig struct {
	providers      []string
	clientID       string
	authorizeURL   string
	tokenURL       string
	scope          string
	extraAuth      map[string]string
	exchangeJSON   bool
	includeState   bool
	userInfoPath   string // appended to baseURL, e.g. GitLab /api/v4/user
	discoverIssuer string // OIDC issuer for runtime discovery (xAI)
	// fixedRedirectURI pins the callback URL for providers whose public OAuth
	// client only registered one loopback URI (Codex). auth.openai.com
	// validates redirect_uri at the authorize step and answers
	// invalid_authorize_request for anything else, so the dashboard-derived
	// <host>/callback must not be used. Empty means "follow the dashboard".
	fixedRedirectURI string
	// fixedPort is the loopback port fixedRedirectURI lives on. A provider with
	// fixedRedirectURI always needs a local listener bound to it; see
	// codex_proxy.go.
	fixedPort int
	// dynamicClientID takes the exchange client_id from the callback rather
	// than the authorize one: ChatGPT registers a fresh oaiapp_ client per
	// sign-in and echoes it back on the callback URL.
	dynamicClientID bool
	// nonce, resource, issuer and verifyIDToken describe the ChatGPT plan
	// (SIWC) authorize/exchange: a per-login nonce, the API resource the
	// token is bound to, and the id_token claims that must match it.
	nonce          bool
	resource       string
	issuer         string
	verifyIDToken  bool
	connPrefix     string
	display        string
	emailFromIDTok bool
}

var pkceProviders = map[string]*pkceConfig{
	"claude": {
		providers:    []string{"claude"},
		clientID:     "9d1c250a-e61b-44d9-88ed-5944d1962f5e",
		authorizeURL: "https://claude.ai/oauth/authorize",
		tokenURL:     "https://api.anthropic.com/v1/oauth/token",
		scope:        "org:create_api_key user:profile user:inference",
		extraAuth:    map[string]string{"code": "true"},
		exchangeJSON: true,
		includeState: true,
		connPrefix:   "claude-",
		display:      "Claude",
	},
	"codex": {
		providers:    []string{"codex"},
		clientID:     "app_EMoamEEZ73f0CkXaXp7hrann",
		authorizeURL: "https://auth.openai.com/oauth/authorize",
		tokenURL:     "https://auth.openai.com/oauth/token",
		scope:        "openid profile email offline_access",
		extraAuth: map[string]string{
			"id_token_add_organizations": "true",
			"codex_cli_simplified_flow":  "true",
			"originator":                 "codex_cli_rs",
		},
		connPrefix:     "cx-",
		display:        "Codex",
		emailFromIDTok: true,
		// Codex CLI's OAuth client has exactly one registered loopback
		// redirect URI. Verified against auth.openai.com: both
		// http://localhost:<dashboardPort>/callback and
		// http://localhost:1455/callback are rejected with
		// invalid_authorize_request; only this literal reaches the login page.
		fixedRedirectURI: codexRedirectURI,
		fixedPort:        codexProxyPort,
	},
	// chatgpt is the ChatGPT plan sign-in (SIWC): a public client that OpenAI
	// registers per sign-in (oaiapp_...), scoped to the API resource rather
	// than the Codex backend. The authorize step uses the shared public
	// client id; the exchange step must use the client id echoed on the
	// callback.
	"chatgpt": {
		providers:       []string{"chatgpt"},
		clientID:        "dynamic_agent_client",
		authorizeURL:    "https://auth.openai.com/api/accounts/authorize",
		tokenURL:        "https://auth.openai.com/api/accounts/oauth/token",
		scope:           "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct",
		extraAuth:       map[string]string{"agent_name_hint": "9RouterX"},
		dynamicClientID: true,
		nonce:           true,
		resource:        "https://api.openai.com/v1",
		issuer:          "https://auth.openai.com",
		verifyIDToken:   true,
		connPrefix:      "cg-",
		display:         "ChatGPT",
		emailFromIDTok:  true,
		// SIWC's loopback redirect is fixed to the literal 127.0.0.1 host;
		// the same listener on 1455 serves it (see codex_proxy.go).
		fixedRedirectURI: chatGPTRedirectURI,
		fixedPort:        codexProxyPort,
	},
	"xai": {
		providers:      []string{"xai"},
		clientID:       "b1a00492-073a-47ea-816f-4c329264a828",
		authorizeURL:   "https://auth.x.ai/oauth2/authorize",
		tokenURL:       "https://auth.x.ai/oauth2/token",
		scope:          "openid profile email offline_access grok-cli:access api:access",
		extraAuth:      map[string]string{"plan": "generic", "referrer": "cli-proxy-api"},
		discoverIssuer: "https://auth.x.ai",
		connPrefix:     "xai-",
		display:        "xAI",
		emailFromIDTok: true,
	},
	"gitlab": {
		providers:    []string{"gitlab"},
		authorizeURL: "https://gitlab.com/oauth/authorize",
		tokenURL:     "https://gitlab.com/oauth/token",
		scope:        "api read_user ai_features",
		userInfoPath: "/api/v4/user",
		connPrefix:   "gl-",
		display:      "GitLab Duo",
	},
	// gitlab-duo is the same GitLab PKCE flow with the ai_features scope the
	// Duo Workflow models need (OmniRoute gitlab-duo.ts, pinned 632d84f5) —
	// the api scope rides along so existing GitLab connections keep working.
	// The registry surfaces this lane as the "gitlab" provider.
	"gitlab-duo": {
		providers:    []string{"gitlab-duo"},
		authorizeURL: "https://gitlab.com/oauth/authorize",
		tokenURL:     "https://gitlab.com/oauth/token",
		scope:        "api read_user ai_features",
		userInfoPath: "/api/v4/user",
		connPrefix:   "gld-",
		display:      "GitLab Duo",
	},
	// openference: public PKCE client (clientId "omniroute", no secret —
	// OmniRoute OPENFERENCE_CONFIG + resolvePublicCred("openference_id"),
	// pinned 632d84f5). Identity comes from the id_token claims. OmniRoute
	// pins its loopback callback to 127.0.0.1:56123/callback; the dashboard
	// flow hands the operator the callback URL to paste, matching the
	// authorize step verified live (200).
	"openference": {
		providers:        []string{"openference"},
		clientID:         "omniroute",
		authorizeURL:     "https://openference.com/app/oauth/authorize",
		tokenURL:         "https://openference.com/oauth/token",
		scope:            "openid profile email model:invoke offline_access",
		connPrefix:       "of-",
		display:          "Openference",
		emailFromIDTok:   true,
		fixedRedirectURI: openferenceRedirectURI,
		fixedPort:        openferenceLoopbackPort,
	},
	// jetbrains: JetBrains AI Assistant / Junie CLI public PKCE client
	// (xrouter src/lib/oauth/providers/jetbrains.js). The loopback callback
	// is pinned to localhost:62345 with path "/" and the inference lane uses
	// the Grazie Lite JWT provisioned after the token exchange. The client id
	// comes from KnownOAuthConfigs so an env override applies here too.
	"jetbrains": {
		providers:        []string{"jetbrains"},
		clientID:         providers.KnownOAuthConfigs["jetbrains"].ClientID,
		authorizeURL:     providers.JetBrainsAuthorizeURL,
		tokenURL:         providers.JetBrainsTokenURL,
		scope:            providers.JetBrainsScope,
		connPrefix:       "jb-",
		display:          "JetBrains AI (Grazie)",
		emailFromIDTok:   true,
		fixedRedirectURI: providers.JetBrainsLoopbackRedirect,
		fixedPort:        providers.JetBrainsLoopbackPort,
	},
}

func pkceLookup(provider string) *pkceConfig {
	if provider == "gitlab-duo" {
		provider = "gitlab"
	}
	if cfg, ok := pkceProviders[provider]; ok {
		return cfg
	}
	return nil
}

// HandlePKCEAuthorize returns the authorization URL + PKCE challenge for a provider.
// GET /api/oauth/pkce/authorize?provider=claude|codex|xai|gitlab&redirect_uri=...&state=...
func (h *OAuthHandler) HandlePKCEAuthorize(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	cfg := pkceLookup(provider)
	if cfg == nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "unsupported provider (want claude|codex|xai|gitlab)")
		return
	}
	redirectURI := callbackRedirectURIFor(cfg, r)
	state := r.URL.Query().Get("state")
	if state == "" {
		state = randomString(32)
	}
	verifier := pkceVerifier()
	challenge := sha256Base64(verifier)
	nonce := ""
	if cfg.nonce {
		nonce = randomString(32)
	}
	// The loopback proxy start must present this pair back, so it is kept
	// server-side rather than trusted from the caller (X-fb59c8c620). The
	// nonce rides along only for providers whose id_token is checked.
	rememberIssuedPKCE(state, verifier, nonce)

	params := url.Values{
		"response_type":         {"code"},
		"client_id":             {cfg.clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {cfg.scope},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}
	// GitLab (incl. gitlab-duo): allow self-hosted base + user OAuth app credentials.
	authorizeURL, tokenURL := cfg.authorizeURL, cfg.tokenURL
	if provider == "gitlab" || provider == "gitlab-duo" {
		base := strings.TrimSuffix(r.URL.Query().Get("baseUrl"), "/")
		if base == "" {
			base = "https://gitlab.com"
		}
		authorizeURL, tokenURL = base+"/oauth/authorize", base+"/oauth/token"
		if cid := r.URL.Query().Get("clientId"); cid != "" {
			params.Set("client_id", cid)
		}
	}
	for k, v := range cfg.extraAuth {
		params.Set(k, v)
	}
	if nonce != "" {
		params.Set("nonce", nonce)
	}
	if cfg.resource != "" {
		params.Set("resource", cfg.resource)
	}
	// xAI: fresh nonce per request + runtime OIDC discovery.
	if provider == "xai" {
		nonce := make([]byte, 16)
		if _, err := rand.Read(nonce); err == nil {
			params.Set("nonce", fmt.Sprintf("%x", nonce))
		}
		if disc, err := discoverOIDCEndpoints(cfg.discoverIssuer); err == nil {
			authorizeURL, tokenURL = disc.authorizeURL, disc.tokenURL
		}
	}

	authURL := authorizeURL + "?" + params.Encode()
	_ = tokenURL
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"url":           authURL,
		"authUrl":       authURL,
		"state":         state,
		"codeVerifier":  verifier,
		"codeChallenge": challenge,
		"redirectUri":   redirectURI,
		"flowType":      "authorization_code_pkce",
		"provider":      provider,
	})
}

// pkceExchangeBody is the JSON payload accepted by POST /api/oauth/pkce/exchange.
type pkceExchangeBody struct {
	Provider     string `json:"provider"`
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
	RedirectUri  string `json:"redirect_uri"`
	State        string `json:"state"`
	Name         string `json:"name"`
	BaseURL      string `json:"baseUrl"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
}

// pkceExchange is one resolved authorization_code exchange. Resolving it once
// keeps the HTTP handler and the Codex loopback proxy — which receives the
// callback on a separate listener and has no dashboard request to parse — on
// exactly one exchange code path.
type pkceExchange struct {
	cfg          *pkceConfig
	provider     string
	code         string
	codeVerifier string
	state        string
	name         string
	redirectURI  string
	clientID     string
	clientSecret string
	tokenURL     string
	base         string // self-hosted GitLab base, "" for hosted providers
	nonce        string
	idClaims     map[string]any
}

// pkceTokens is the token endpoint's response, normalized across providers.
type pkceTokens struct {
	AccessToken       string
	RefreshToken      string
	ExpiresIn         int
	Scope             string
	IDToken           string
	EarliestRefreshAt string
}

// pkceExchangeResult reports a completed exchange to HTTP and proxy callers.
type pkceExchangeResult struct {
	ConnectionID string
	Name         string
	Email        string
}

// exchangeError carries the HTTP status a failed exchange step surfaces as.
type exchangeError struct {
	status  int
	message string
}

func (e *exchangeError) Error() string { return e.message }

func exchangeFail(status int, format string, args ...any) *exchangeError {
	return &exchangeError{status: status, message: fmt.Sprintf(format, args...)}
}

// resolvePKCEExchange validates the request and fills in the provider's
// endpoints. The only network I/O is xAI's OIDC discovery; everything else is
// pure validation so a bad request never reaches the token endpoint.
func resolvePKCEExchange(body pkceExchangeBody, r *http.Request) (*pkceExchange, *exchangeError) {
	cfg := pkceLookup(body.Provider)
	if cfg == nil {
		return nil, exchangeFail(http.StatusBadRequest, "unsupported provider (want claude|codex|chatgpt|xai|gitlab)")
	}
	code := body.Code
	if i := strings.Index(code, "#"); i >= 0 { // Claude appends state after #
		code = code[:i]
	}
	if body.Provider == "jetbrains" { // accepts a pasted callback URL too
		code = cleanJetBrainsCode(code)
	}
	if code == "" {
		return nil, exchangeFail(http.StatusBadRequest, "missing code parameter")
	}
	if body.CodeVerifier == "" {
		return nil, exchangeFail(http.StatusBadRequest, "missing codeVerifier parameter")
	}

	ex := &pkceExchange{
		cfg:          cfg,
		provider:     body.Provider,
		code:         code,
		codeVerifier: body.CodeVerifier,
		state:        body.State,
		name:         body.Name,
		redirectURI:  exchangeRedirectURIFor(cfg, r, body.RedirectURI, body.RedirectUri),
		clientID:     cfg.clientID,
		clientSecret: body.ClientSecret,
		tokenURL:     cfg.tokenURL,
	}
	if cfg.dynamicClientID {
		if !validDynamicClientID(body.ClientID) {
			return nil, exchangeFail(http.StatusBadRequest, "missing or invalid client_id from the ChatGPT callback")
		}
		ex.clientID = body.ClientID
	}
	if cfg.verifyIDToken {
		issued, ok := claimIssuedPKCESession(ex.state, ex.codeVerifier)
		if !ok {
			return nil, exchangeFail(http.StatusBadRequest, "login session expired or state mismatch; start the sign-in again")
		}
		ex.nonce = issued.nonce
		if ex.nonce == "" {
			return nil, exchangeFail(http.StatusBadRequest, "login session is missing its nonce; start the sign-in again")
		}
	}
	if body.Provider == "gitlab" || body.Provider == "gitlab-duo" {
		ex.provider = "gitlab"
		ex.base = strings.TrimSuffix(body.BaseURL, "/")
		if ex.base == "" {
			ex.base = "https://gitlab.com"
		}
		// baseUrl is caller-supplied and the token request carries the client
		// secret, so it passes the same gate as the GitLab PAT path:
		// metadata endpoints unconditionally, private/loopback targets only
		// under the operator's opt-in. The guarded transport re-checks the
		// resolved address at dial time.
		ctx := context.Background()
		if r != nil {
			ctx = r.Context()
		}
		if handlerutil.IsCloudMetadataURL(ctx, ex.base) {
			return nil, exchangeFail(http.StatusBadRequest, "GitLab base URL is not allowed")
		}
		if !proxy.IsPrivateNetworkingAllowed() {
			if err := handlerutil.AssertPublicURL(ex.base); err != nil {
				return nil, exchangeFail(http.StatusBadRequest, "GitLab base URL is not allowed")
			}
		}
		ex.tokenURL = ex.base + "/oauth/token"
		if body.ClientID != "" {
			ex.clientID = body.ClientID
		}
	}
	if body.Provider == "xai" {
		if disc, err := discoverOIDCEndpoints(cfg.discoverIssuer); err == nil {
			ex.tokenURL = disc.tokenURL
		}
	}
	return ex, nil
}

// requestToken swaps the authorization code for tokens. Providers differ only
// in request encoding (Claude uses a JSON body, everyone else form-encoded)
// and in whether state rides along.
func (ex *pkceExchange) requestToken(ctx context.Context) (*pkceTokens, *exchangeError) {
	var tokenReq *http.Request
	var err error
	if ex.cfg.exchangeJSON { // Claude: JSON body incl. state
		payload := map[string]string{
			"code":          ex.code,
			"grant_type":    "authorization_code",
			"client_id":     ex.clientID,
			"redirect_uri":  ex.redirectURI,
			"code_verifier": ex.codeVerifier,
		}
		if ex.cfg.includeState {
			payload["state"] = ex.state
		}
		raw, _ := json.Marshal(payload)
		if tokenReq, err = http.NewRequestWithContext(ctx, http.MethodPost, ex.tokenURL, bytes.NewReader(raw)); err != nil {
			return nil, exchangeFail(http.StatusInternalServerError, "create token request failed")
		}
		tokenReq.Header.Set("Content-Type", "application/json")
	} else { // codex / xai / gitlab: form body
		form := url.Values{
			"grant_type":    {"authorization_code"},
			"client_id":     {ex.clientID},
			"code":          {ex.code},
			"redirect_uri":  {ex.redirectURI},
			"code_verifier": {ex.codeVerifier},
		}
		if ex.cfg.resource != "" {
			form.Set("resource", ex.cfg.resource)
		}
		if ex.clientSecret != "" {
			form.Set("client_secret", ex.clientSecret)
		}
		if tokenReq, err = http.NewRequestWithContext(ctx, http.MethodPost, ex.tokenURL, strings.NewReader(form.Encode())); err != nil {
			return nil, exchangeFail(http.StatusInternalServerError, "create token request failed")
		}
		tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	tokenReq.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	if ex.provider == "gitlab" {
		// Caller-supplied base: re-check the resolved address at dial time,
		// and never follow a redirect — a 307/308 would replay the form
		// body, client_secret included, to a host the gate never judged.
		client.Transport = proxy.NewSafeTransport()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		return nil, exchangeFail(http.StatusBadGateway, "token exchange failed: %v", err)
	}
	defer func() { _ = tokenResp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 1<<20))
	if err != nil {
		return nil, exchangeFail(http.StatusBadGateway, "failed to read token response")
	}
	if tokenResp.StatusCode != http.StatusOK {
		log.Warn("oauth", "pkce token exchange non-200", "provider", ex.provider, "status", tokenResp.StatusCode, "bytes", len(respBody))
		return nil, exchangeFail(http.StatusBadGateway, "token exchange returned status %d: %s", tokenResp.StatusCode, string(respBody))
	}
	var wire struct {
		AccessToken       string `json:"access_token"`
		RefreshToken      string `json:"refresh_token"`
		ExpiresIn         int    `json:"expires_in"`
		Scope             string `json:"scope"`
		IDToken           string `json:"id_token"`
		EarliestRefreshAt any    `json:"earliest_refresh_at"`
	}
	if err := json.Unmarshal(respBody, &wire); err != nil {
		return nil, exchangeFail(http.StatusBadGateway, "failed to decode token response")
	}
	if wire.AccessToken == "" {
		return nil, exchangeFail(http.StatusBadGateway, "missing access_token in token response")
	}
	if ex.cfg.verifyIDToken {
		claims, err := verifyIDTokenClaims(wire.IDToken, ex.clientID, ex.nonce, ex.cfg.issuer)
		if err != nil {
			return nil, exchangeFail(http.StatusBadGateway, "ChatGPT identity check failed: %v", err)
		}
		ex.idClaims = claims
	}
	return &pkceTokens{
		AccessToken:       wire.AccessToken,
		RefreshToken:      wire.RefreshToken,
		ExpiresIn:         wire.ExpiresIn,
		Scope:             wire.Scope,
		IDToken:           wire.IDToken,
		EarliestRefreshAt: rawJSONString(wire.EarliestRefreshAt),
	}, nil
}

// buildConnectionData maps tokens plus provider-specific claims onto the
// connection's stored data blob. Codex additionally keeps the ChatGPT account
// id and plan from the id_token: the codex endpoint rejects requests that do
// not carry chatgpt-account-id, and plan type drives quota routing.
func (ex *pkceExchange) buildConnectionData(ctx context.Context, tokens *pkceTokens) (map[string]any, string) {
	email, extra := "", map[string]any{}
	if ex.cfg.emailFromIDTok {
		info := codexAccountInfo(tokens.IDToken)
		email = firstNonEmpty(info.Email, extractEmailFromJWT(tokens.IDToken))
		if tokens.IDToken != "" {
			extra["idToken"] = tokens.IDToken
		}
		if info.AccountID != "" || info.PlanType != "" || ex.cfg.verifyIDToken {
			psd := map[string]any{}
			if info.AccountID != "" {
				psd["chatgptAccountId"] = info.AccountID
			}
			if info.PlanType != "" {
				psd["chatgptPlanType"] = info.PlanType
			}
			if ex.cfg.verifyIDToken {
				psd["issuer"] = ex.cfg.issuer
				psd["clientId"] = ex.clientID
				psd["scopes"] = tokens.Scope
				if sub, _ := ex.idClaims["sub"].(string); sub != "" {
					psd["subject"] = sub
				}
				if tokens.EarliestRefreshAt != "" {
					psd["earliestRefreshAt"] = tokens.EarliestRefreshAt
				}
			}
			extra["providerSpecificData"] = psd
		}
	}
	if ex.provider == "gitlab" {
		psd := map[string]any{"baseUrl": ex.base, "clientId": ex.clientID}
		if ex.clientSecret != "" {
			psd["clientSecret"] = ex.clientSecret
		}
		extra["providerSpecificData"] = psd
		extra["gitlabBaseUrl"] = ex.base
	}
	if ex.cfg.userInfoPath != "" && ex.base != "" { // GitLab: fetch user profile
		if u, err := fetchOAuthUserInfo(ctx, ex.base+ex.cfg.userInfoPath, tokens.AccessToken, proxy.NewSafeTransport()); err == nil {
			if v, _ := u["email"].(string); v != "" {
				email = v
			} else if v, _ := u["public_email"].(string); v != "" {
				email = v
			}
			extra["gitlabUser"] = u
			extra["gitlabBaseUrl"] = ex.base
		}
	}

	if ex.provider == "jetbrains" {
		// The OAuth tokens alone cannot call the inference lane: exchange the
		// id_token for the Grazie Lite license JWT (xrouter mapTokens). The
		// exchange is best-effort, so a login still completes without it and
		// a later refresh can provision it.
		licenseID, grazieJWT := providers.ObtainJetBrainsLicense(ctx, nil, tokens.IDToken)
		idClaims, _ := decodeJWTClaims(tokens.IDToken)
		grazieClaims, _ := decodeJWTClaims(grazieJWT)
		if email == "" {
			email = firstNonEmpty(
				rawJSONString(idClaims["email"]),
				rawJSONString(grazieClaims["ownerEmail"]),
				rawJSONString(idClaims["jbaLogin"]),
				"jetbrains-user",
			)
		}
		psd := map[string]any{"licenseId": firstNonEmpty(licenseID, "GZL")}
		if grazieJWT != "" {
			psd["grazieJwt"] = grazieJWT
		}
		if sub := rawJSONString(idClaims["sub"]); sub != "" {
			psd["sub"] = sub
		}
		extra["providerSpecificData"] = psd
	}

	dataMap := map[string]any{"apiKey": tokens.AccessToken, "accessToken": tokens.AccessToken}
	if tokens.RefreshToken != "" {
		dataMap["refreshToken"] = tokens.RefreshToken
	}
	if email != "" {
		dataMap["email"] = email
	}
	for k, v := range extra {
		dataMap[k] = v
	}
	if tokens.ExpiresIn > 0 {
		dataMap["expiresAt"] = time.Now().Add(time.Duration(tokens.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	return dataMap, email
}

// validateCodexConnectionData fails a codex login whose id_token carried no
// ChatGPT account id. The codex backend rejects every request without the
// chatgpt-account-id header, so persisting such a connection would authorize
// a login that can never complete a single call.
func validateCodexConnectionData(provider string, dataMap map[string]any) *exchangeError {
	if provider != "codex" {
		return nil
	}
	if psd, _ := dataMap["providerSpecificData"].(map[string]any); strVal(psd, "chatgptAccountId") == "" {
		return exchangeFail(http.StatusBadGateway,
			"codex login did not return a ChatGPT account id — please try logging in again")
	}
	return nil
}

// completePKCEExchange runs the token swap and persists the resulting
// connection, returning the outcome shared by the HTTP and proxy paths.
func (h *OAuthHandler) completePKCEExchange(ctx context.Context, ex *pkceExchange) (pkceExchangeResult, *exchangeError) {
	tokens, fail := ex.requestToken(ctx)
	if fail != nil {
		return pkceExchangeResult{}, fail
	}
	dataMap, email := ex.buildConnectionData(ctx, tokens)
	if fail := validateCodexConnectionData(ex.provider, dataMap); fail != nil {
		return pkceExchangeResult{}, fail
	}
	connName := connectionDisplayName(ex.provider, ex.name, email, ex.cfg.display)
	connID := ex.cfg.connPrefix + shortHash(tokens.AccessToken)
	if err := h.persistConnection(connID, ex.provider, connName, dataMap, tokens.RefreshToken); err != nil {
		return pkceExchangeResult{}, exchangeFail(http.StatusInternalServerError, "failed to save connection: %v", err)
	}
	return pkceExchangeResult{ConnectionID: connID, Name: connName, Email: email}, nil
}

// persistConnection upserts a connection row, keeping the stored refresh token
// when the provider's response omitted one (Codex only rotates it on the
// first exchange).
func (h *OAuthHandler) persistConnection(connID, provider, connName string, dataMap map[string]any, refreshToken string) error {
	if h.Repo == nil || h.Repo.RawDB() == nil {
		return nil
	}
	if refreshToken == "" {
		var existing string
		if err := h.Repo.RawDB().QueryRowContext(context.Background(), "SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&existing); err == nil && existing != "" {
			var old map[string]any
			if jerr := json.Unmarshal([]byte(existing), &old); jerr == nil {
				if rt, ok := old["refreshToken"].(string); ok && rt != "" {
					dataMap["refreshToken"] = rt
				}
			}
		}
	}
	dataBytes, err := json.Marshal(dataMap)
	if err != nil {
		return fmt.Errorf("marshal connection data: %w", err)
	}
	var existing string
	if err := h.Repo.RawDB().QueryRowContext(context.Background(), "SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&existing); err == nil && existing != "" {
		// Through the repo: it seals the credential fields before the write,
		// which a raw UPDATE bypasses.
		return h.Repo.UpdateConnectionData(connID, string(dataBytes))
	}
	priority := h.Repo.ResolveDefaultPriority(provider)
	return h.Repo.CreateProviderConnectionFull(connID, provider, "oauth", connName, &priority, string(dataBytes))
}

// HandlePKCEExchange exchanges the authorization code and stores the connection.
// POST /api/oauth/pkce/exchange
func (h *OAuthHandler) HandlePKCEExchange(w http.ResponseWriter, r *http.Request) {
	var body pkceExchangeBody
	if !readOptionalJSONBody(w, r, &body) {
		return
	}
	ex, fail := resolvePKCEExchange(body, r)
	if fail != nil {
		handlerutil.WriteJSONError(w, fail.status, fail.message)
		return
	}
	res, fail := h.completePKCEExchange(r.Context(), ex)
	if fail != nil {
		handlerutil.WriteJSONError(w, fail.status, fail.message)
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "authorized", "id": res.ConnectionID, "connectionId": res.ConnectionID,
		"provider": ex.provider, "name": res.Name, "email": res.Email,
	})
}

// pkceVerifier generates a PKCE code verifier (unreserved chars only).
func pkceVerifier() string {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		return randomString(64)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

type oidcEndpoints struct{ authorizeURL, tokenURL string }

// discoverOIDCEndpoints fetches OIDC discovery, falling back to static config.
func discoverOIDCEndpoints(issuer string) (oidcEndpoints, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcEndpoints{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return oidcEndpoints{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return oidcEndpoints{}, fmt.Errorf("discovery status %d", resp.StatusCode)
	}
	var doc struct {
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return oidcEndpoints{}, fmt.Errorf("bad discovery doc")
	}
	if !strings.HasPrefix(doc.AuthorizationEndpoint, "https://") || !strings.HasPrefix(doc.TokenEndpoint, "https://") {
		return oidcEndpoints{}, fmt.Errorf("non-https discovery endpoints")
	}
	return oidcEndpoints{doc.AuthorizationEndpoint, doc.TokenEndpoint}, nil
}

// fetchOAuthUserInfo GETs a bearer-authenticated userinfo endpoint. A nil
// transport keeps the default client; callers dialing a caller-supplied base
// (GitLab) pass the SSRF-guarded transport.
func fetchOAuthUserInfo(ctx context.Context, userInfoURL, accessToken string, transport http.RoundTripper) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	if transport != nil {
		// Caller-supplied base (GitLab): a redirect would carry the bearer
		// request to a host the SSRF gate never judged.
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// issuedPKCE records the state->verifier pairs this server minted in
// HandlePKCEAuthorize. A loopback proxy start must present a pair from here,
// so a caller cannot register a state and verifier of its own choosing
// (X-fb59c8c620). An entry is claimed once, like the Devin login sessions.
var issuedPKCE = struct {
	sync.Mutex
	sessions map[string]issuedPKCESession
}{sessions: make(map[string]issuedPKCESession)}

type issuedPKCESession struct {
	verifier string
	nonce    string
	created  time.Time
}

const (
	issuedPKCETTL = 10 * time.Minute
	issuedPKECap  = 256
)

func rememberIssuedPKCE(state, verifier string, nonce ...string) {
	n := ""
	if len(nonce) > 0 {
		n = nonce[0]
	}
	issuedPKCE.Lock()
	defer issuedPKCE.Unlock()
	for key, session := range issuedPKCE.sessions {
		if time.Since(session.created) > issuedPKCETTL {
			delete(issuedPKCE.sessions, key)
		}
	}
	if len(issuedPKCE.sessions) >= issuedPKECap {
		var oldestKey string
		var oldest time.Time
		for key, session := range issuedPKCE.sessions {
			if oldestKey == "" || session.created.Before(oldest) {
				oldestKey, oldest = key, session.created
			}
		}
		delete(issuedPKCE.sessions, oldestKey)
	}
	issuedPKCE.sessions[state] = issuedPKCESession{verifier: verifier, nonce: n, created: time.Now()}
}

func claimIssuedPKCESession(state, verifier string) (issuedPKCESession, bool) {
	issuedPKCE.Lock()
	defer issuedPKCE.Unlock()
	session, ok := issuedPKCE.sessions[state]
	if !ok || session.verifier != verifier || time.Since(session.created) > issuedPKCETTL {
		return issuedPKCESession{}, false
	}
	delete(issuedPKCE.sessions, state)
	return session, true
}

func claimIssuedPKCE(state, verifier string) bool {
	_, ok := claimIssuedPKCESession(state, verifier)
	return ok
}

// validDynamicClientID matches the per-sign-in public client id OpenAI
// returns to the ChatGPT callback (oaiapp_...).
func validDynamicClientID(id string) bool {
	const prefix = "oaiapp_"
	if !strings.HasPrefix(id, prefix) || len(id) == len(prefix) {
		return false
	}
	for _, r := range id[len(prefix):] {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// verifyIDTokenClaims checks the id_token claims the token endpoint is
// responsible for: the nonce it just issued, the audience (the client id used
// in the exchange), the issuer, and expiry. The signature is deliberately not
// verified here: the token arrived over TLS directly from the issuer's token
// endpoint, which OIDC Core 3.1.3.7 accepts as the authentication of the
// issuer; a JWKS check would need a bundled key set or a live fetch.
func verifyIDTokenClaims(idToken, clientID, nonce, issuer string) (map[string]any, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil, fmt.Errorf("token response has no usable id_token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("id_token payload is not base64url: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("id_token payload is not JSON: %w", err)
	}
	if iss, _ := claims["iss"].(string); iss != issuer {
		return nil, fmt.Errorf("id_token issuer %q does not match %q", iss, issuer)
	}
	gotNonce, _ := claims["nonce"].(string)
	if gotNonce == "" || gotNonce != nonce {
		return nil, fmt.Errorf("id_token nonce does not match the login attempt")
	}
	audiences := idTokenAudiences(claims["aud"])
	matched := false
	for _, aud := range audiences {
		if aud == clientID {
			matched = true
			break
		}
	}
	if !matched {
		return nil, fmt.Errorf("id_token audience does not include client id %q", clientID)
	}
	if len(audiences) > 1 {
		if azp, _ := claims["azp"].(string); azp != clientID {
			return nil, fmt.Errorf("id_token has multiple audiences without azp %q", clientID)
		}
	}
	if exp, ok := claims["exp"].(float64); !ok || float64(time.Now().Unix()) >= exp {
		return nil, fmt.Errorf("id_token is expired or has no exp")
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, fmt.Errorf("id_token has no subject")
	}
	return claims, nil
}

func idTokenAudiences(raw any) []string {
	switch v := raw.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func rawJSONString(raw any) string {
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return fmt.Sprintf("%.0f", v)
	default:
		return fmt.Sprint(v)
	}
}

// cleanJetBrainsCode accepts either the bare authorization code or the full
// loopback callback URL the browser lands on (http://localhost:62345/?code=...),
// matching xrouter's exchange cleanup so a pasted URL still works.
func cleanJetBrainsCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" || (!strings.Contains(code, "://") && !strings.Contains(code, "code=") && !strings.HasPrefix(code, "/")) {
		return code
	}
	raw := code
	switch {
	case strings.HasPrefix(raw, "http"):
	case strings.HasPrefix(raw, "/"):
		raw = "http://localhost" + raw
	default:
		raw = "http://localhost/" + raw
	}
	if u, err := url.Parse(raw); err == nil {
		if v := u.Query().Get("code"); v != "" {
			return v
		}
	}
	return code
}
