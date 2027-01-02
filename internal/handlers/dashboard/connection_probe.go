// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
	"github.com/yanstd888/9routerx/internal/translator"
)

// Port of upstream src/app/api/providers/[id]/test/testUtils.js: a real probe
// for one connection (api-key/compatible and OAuth), plus status write-back.
//
// Differences from upstream, kept intentionally:
//   - Token refresh reuses the Go refresher registry (internal/proxy/oauth) and
//     the client IDs in providers.KnownOAuthConfigs, so providers upstream
//     refreshes with configs we do not carry (kimi, kimi-coding, kiro) report
//     "Token expired"/"Token invalid or revoked" instead of silently refreshing.
//   - Upstream's proactive codex "maxRefreshAgeMs" stale-window refresh is not
//     ported; the expiresAt lead window below is used for every provider, at
//     the width that provider's registry entry asks for (providers.RefreshLead)
//     rather than the flat default upstream falls back to.
const (
	// connectionProbeTimeout mirrors upstream's AbortSignal.timeout(15000).
	connectionProbeTimeout = 15 * time.Second
	// connectionProxyProbeTimeout mirrors the proxy pool test timeout.
	connectionProxyProbeTimeout = 5 * time.Second

	grokCLIProbeURL          = "https://cli-chat-proxy.grok.com/v1/user"
	grokCLIProbeUA           = providers.GrokCLIPagerUserAgent
	kimchiProbeURL           = "https://api.cast.ai/v1/llm/openai/supported-providers"
	kilocodeProbeURL         = "https://api.kilo.ai/api/profile"
	clineProbeURL            = "https://api.cline.bot/api/v1/users/me"
	googleUserinfoURL        = "https://www.googleapis.com/oauth2/v1/userinfo?alt=json"
	codexProbeURL            = "https://chatgpt.com/backend-api/codex/responses"
	cloudCodeAssistProbeURL  = "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"
	cloudCodeAssistProbeBody = `{"metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}`
	// Opt-in chat probe (probeChat:true, default OFF): one generateContent
	// on the endpoint the chat lane actually dials for this connection
	// (chatProbeTarget derives it; the host is never fixed here), cheapest
	// entitled flash tier per provider, output capped at a single token.
	// Auth (loadCodeAssist) stayed green through the 2026-12-31 host-429
	// incident while every chat request failed; only a real generation
	// exercises host + project + model entitlement + quota bucket together.
	// Meta's Model API lists its own catalogue for the credential that is
	// being tested, which is the same call the dashboard's live-model import
	// makes — a 401/403 is the only invalid answer. This is the Muse Code
	// subscription's connection probe as well as the pasted API key's: both
	// store the minted Model API key as the bearer token.
	museProbeURL    = "https://api.meta.ai/v1/models"
	museProbeAPIKey = "muse-spark-1.3"
	// v1m has no /models endpoint; the cheapest call that proves a key is a
	// single-token System One evaluation (upstream validateUrl defaults to
	// the provider's chat base URL).
	v1mProbeURL   = "https://v1m.ir/v1/systemone"
	v1mProbeModel = "rev-latest"
	// MiniMax Code publishes its model catalogue on the agent gateway (the
	// same endpoint the dashboard imports from), so a connection probe is a
	// plain bearer call there: a 401/403 is the only invalid answer.
	miniMaxCodeCatalogURL       = "https://agent.minimax.cn/mavis/api/v1/models?region=cn&buildEnv=prod"
	miniMaxCodeGlobalCatalogURL = "https://agent.minimax.io/mavis/api/v1/models?region=en&buildEnv=prod"
	// Upstream accepts any non-401/403 answer as proof the credentials work.
)

// AnthropicValidationModel is the model an Anthropic-compatible endpoint is
// probed with when the connection names none itself — no defaultModel and no
// providerSpecificData.assignedModel — for both the dashboard connection test
// and provider-node validation. Upstream hardcoded "claude-3-haiku-20240307",
// which Anthropic has since retired, so probing a valid API key against it
// now fails. The id is the one the model registry and pricing tables already
// carry ("claude-haiku-4-5-20251001"), so a probe never names a model the rest
// of the app does not know.
const AnthropicValidationModel = "claude-haiku-4-5-20251001"

// connectionProbeData is the connection blob the probe reads, mirroring the
// fields upstream's testUtils.js touches.
type connectionProbeData struct {
	APIKey                 string         `json:"apiKey"`
	AccessToken            string         `json:"accessToken"`
	RefreshToken           string         `json:"refreshToken"`
	ExpiresAt              string         `json:"expiresAt"`
	DefaultModel           string         `json:"defaultModel"`
	BaseURL                string         `json:"baseUrl"`
	ProjectID              string         `json:"projectId"`
	ProviderSpecificData   map[string]any `json:"providerSpecificData"`
	ConnectionProxyEnabled bool           `json:"connectionProxyEnabled"`
	ConnectionProxyURL     string         `json:"connectionProxyUrl"`
	ConnectionNoProxy      string         `json:"connectionNoProxy"`
}

// probeOutcome is one connection-test result. valid=false + message mirrors
// upstream's {valid, error}; tokens is set when a refresh happened.
type probeOutcome struct {
	valid     bool
	message   string
	refreshed bool
	tokens    *oauth.TokenResult
	// status is the upstream HTTP status when the probe received one. It lets
	// persistProbeResult distinguish a quota 429 from an auth failure without
	// parsing provider-specific error prose.
	status int
	// kind names what the probe actually exercised ("auth-loadCodeAssist",
	// "chat", ...); chatTested is true only when a real chat/generation
	// request ran. An auth probe must never read as "chat works": the
	// Antigravity loadCodeAssist probe stayed green while chat 429'd.
	kind       string
	chatTested bool
	// servingProvider/probeModel/probeHost name what actually served a
	// chat probe, so a flash-tier success is never read as proof for
	// every model on the connection. Empty unless chat ran.
	servingProvider string
	probeModel      string
	probeHost       string
	probeUsage      map[string]any
	// noteOnly keeps a success message out of lastError: a chat probe
	// that served is not a warning.
	noteOnly bool
}

// connectionProbeDo performs the outbound request of a connection test.
// Package-level so tests can stub the network, mirroring validateProbeDo.
var connectionProbeDo = func(ctx context.Context, client *http.Client, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, connectionProbeTimeout)
	defer cancel()

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return 0, nil, err
	}
	setProbeHeaders(req, headers)
	if client == nil {
		client = defaultProbeClient
	}
	resp, err := client.Do(req)
	if isProxyFailure(err, resp) && !proxyForbidsDirectProbe(client) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		var directReader io.Reader
		if len(body) > 0 {
			directReader = bytes.NewReader(body)
		}
		if directReq, dErr := http.NewRequestWithContext(ctx, method, rawURL, directReader); dErr == nil {
			setProbeHeaders(directReq, headers)
			if directResp, dErr2 := directProbeClient.Do(directReq); dErr2 == nil {
				resp = directResp
				err = nil
			}
		}
	}
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, out, err
}

// oauthProbeConfig mirrors OAUTH_TEST_CONFIG in upstream testUtils.js.
type oauthProbeConfig struct {
	url             string
	buildURL        func(token string) string
	method          string
	authHeader      string
	authPrefix      string
	extraHeaders    map[string]string
	body            string
	acceptStatuses  []int
	softFailMessage map[int]string
	checkExpiry     bool
	refreshable     bool
	tokenExists     bool
	noAuth          bool
}

// oauthProbeConfigs is the per-provider OAuth probe matrix.
var oauthProbeConfigs = map[string]oauthProbeConfig{
	"claude": {checkExpiry: true, refreshable: true},
	"codex": {
		url:            codexProbeURL,
		method:         http.MethodPost,
		authHeader:     "Authorization",
		authPrefix:     "Bearer ",
		extraHeaders:   map[string]string{"Content-Type": "application/json", "originator": "codex_cli_rs", "User-Agent": "codex_cli_rs/" + providers.CodexCLIVersionDefault, "version": providers.CodexCLIVersionDefault},
		body:           `{"model":"gpt-5.3-codex","input":[],"stream":false,"store":false}`,
		acceptStatuses: []int{http.StatusBadRequest},
		refreshable:    true,
	},
	"gemini-cli": {
		url: googleUserinfoURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ", refreshable: true,
	},
	"antigravity": {
		url: googleUserinfoURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ", refreshable: true,
	},
	"github": {
		url: "https://api.github.com/user", method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ",
		extraHeaders: map[string]string{"User-Agent": "9Router", "Accept": "application/vnd.github+json"},
	},
	// JetBrains' models endpoint is the licence check: the Grazie JWT rides in
	// a custom header (no bearer prefix) and 401/403 means it expired or was
	// revoked. The probe swaps in the stored grazieJwt for the OAuth token.
	"jetbrains": {
		url: providers.JetBrainsModelsURL, method: http.MethodGet,
		authHeader:   "Grazie-Authenticate-JWT",
		extraHeaders: map[string]string{"Grazie-Agent": `{"name":"Pulse","version":"1"}`, "Accept": "application/json"},
		refreshable:  true,
	},
	"iflow": {
		buildURL: func(token string) string {
			return "https://iflow.cn/api/oauth/getUserInfo?accessToken=" + url.QueryEscape(token)
		},
		method: http.MethodGet, noAuth: true,
	},
	"kiro":        {checkExpiry: true, refreshable: true},
	"qoder":       {url: "https://openapi.qoder.sh/api/v1/userinfo", method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer "},
	"qoder-cn":    {url: "https://openapi.qoder.com.cn/api/v1/userinfo", method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer "},
	"qoder-team":  {url: "https://openapi.qoder.com.cn/api/v1/userinfo", method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer "},
	"kimi":        {checkExpiry: true, refreshable: true},
	"kimi-coding": {checkExpiry: true, refreshable: true},
	// MiniMax Code publishes its own catalogue on the agent gateway, so the
	// probe proves the credential the same way the quota read does — and the
	// token is refreshable, unlike the API-key MiniMax providers.
	"minimax-code":        {url: miniMaxCodeCatalogURL, method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer ", checkExpiry: true, refreshable: true},
	"minimax-code-global": {url: miniMaxCodeGlobalCatalogURL, method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer ", checkExpiry: true, refreshable: true},
	// A Muse Code subscription stores the minted Model API key as its bearer
	// token, so the catalogue call proves the credential exactly the same way
	// it does for a pasted dev.meta.ai key — and there is nothing to refresh,
	// which is why refreshable stays off.
	"muse": {
		url: museProbeURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ",
		extraHeaders: map[string]string{
			"Accept":        "application/json",
			"x-api-version": "1.0.0",
		},
	},
	"nous": {
		url:          providers.NousChatCompletionsURL,
		method:       http.MethodPost,
		authHeader:   "Authorization",
		authPrefix:   "Bearer ",
		extraHeaders: map[string]string{"Content-Type": "application/json"},
		body:         `{"model":"` + providers.NousValidationModel + `","messages":[{"role":"user","content":"` + probeMessageContent + `"}],"max_tokens":1,"stream":false}`,
		refreshable:  true,
	},
	"cursor":         {tokenExists: true},
	"kilocode":       {url: kilocodeProbeURL, method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer "},
	"cline":          {refreshable: true},
	"clinepass":      {refreshable: true},
	"freebuff":       {},
	"gitlab":         {url: "https://gitlab.com/api/v4/user", method: http.MethodGet, authHeader: "Authorization", authPrefix: "Bearer "},
	"codebuddy-cn":   {tokenExists: true},
	"codebuddy-intl": {tokenExists: true},
	// The stored credential only authorizes the account API; model access
	// needs a minted LLM token, so the test walks both layers (probeZed).
	"windsurf": {tokenExists: true},
	"trae":     {tokenExists: true},
	"devin":    {tokenExists: true},
	"kimchi": {
		url: kimchiProbeURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ",
		extraHeaders: map[string]string{"Accept": "application/json", "User-Agent": "kimchi/0.1.40"},
	},
	"grok-cli": {
		url: grokCLIProbeURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ",
		extraHeaders: map[string]string{
			"Accept":                   "application/json",
			"User-Agent":               grokCLIProbeUA,
			"x-xai-token-auth":         "xai-grok-cli",
			"x-grok-client-identifier": providers.GrokCLIPagerIdentifier,
			"x-grok-client-version":    providers.GrokCLIVersion,
		},
		refreshable:    true,
		acceptStatuses: []int{http.StatusPaymentRequired},
		softFailMessage: map[int]string{
			http.StatusPaymentRequired: "Connected, but Grok Build credits are exhausted (spending limit). Add credits or upgrade SuperGrok.",
		},
	},
	"xai": {
		url: grokCLIProbeURL, method: http.MethodGet,
		authHeader: "Authorization", authPrefix: "Bearer ",
		extraHeaders: map[string]string{
			"Accept":                   "application/json",
			"User-Agent":               grokCLIProbeUA,
			"x-xai-token-auth":         "xai-grok-cli",
			"x-grok-client-identifier": providers.GrokCLIPagerIdentifier,
			"x-grok-client-version":    providers.GrokCLIVersion,
		},
		refreshable:    true,
		acceptStatuses: []int{http.StatusPaymentRequired},
		softFailMessage: map[int]string{
			http.StatusPaymentRequired: "Connected, but Grok Build credits are exhausted (spending limit). Add credits or upgrade SuperGrok.",
		},
	},
}

// HandleTestConnection handles POST /api/providers/{id}/test and
// POST /api/connections/{id}/test.
//
// It runs the provider probe for one connection, persists the outcome
// (testStatus/lastError/lastErrorAt, refreshed OAuth tokens) and answers
// {valid, error, refreshed} like upstream's route handler.
func (h *DashboardHandler) HandleTestConnection(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing connection id")
		return
	}
	conn, err := h.Repo.GetProviderConnectionByID(id)
	if err != nil || conn == nil {
		handlerutil.WriteJSON(w, http.StatusNotFound, map[string]any{
			"valid": false,
			"error": "Connection not found",
		})
		return
	}

	raw, _ := decodeConnectionData(conn.Data)
	if raw == nil {
		raw = map[string]any{}
	}
	data := parseConnectionProbeData(raw)

	// A probe started from the gateway's own machine may target a service on
	// it (a local ollama or LM Studio behind a custom node); the guarded
	// probe client otherwise refuses loopback. Remote callers get no marker.
	// Opt-in chat probe: absent/empty body (every existing caller) keeps
	// the historical auth-only probe byte-identical and spends no quota.
	probeChat := false
	if r.Body != nil {
		if body, err := io.ReadAll(io.LimitReader(r.Body, 4096)); err == nil && len(bytes.TrimSpace(body)) > 0 {
			var opts struct {
				ProbeChat bool `json:"probeChat"`
			}
			if err := json.Unmarshal(body, &opts); err != nil {
				handlerutil.WriteJSON(w, http.StatusBadRequest, map[string]any{
					"valid": false,
					"error": "invalid probe options",
				})
				return
			}
			probeChat = opts.ProbeChat
		}
	}
	probeCtx := r.Context()
	if nodeRequestIsLocal(r) {
		probeCtx = proxy.WithAllowLoopback(probeCtx)
	}
	out := h.testSingleConnection(probeCtx, conn, data, raw, probeChat)
	h.persistProbeResult(conn, raw, out)

	payload := map[string]any{
		"valid":      out.valid,
		"error":      nil,
		"refreshed":  out.refreshed,
		"probeKind":  out.kind,
		"chatTested": out.chatTested,
	}
	if out.message != "" && !out.valid {
		payload["error"] = out.message
	}
	if out.message != "" && out.valid {
		payload["note"] = out.message
	}
	if out.servingProvider != "" {
		payload["servingProvider"] = out.servingProvider
		payload["probeModel"] = out.probeModel
		payload["probeHost"] = out.probeHost
	}
	if len(out.probeUsage) > 0 {
		payload["probeUsage"] = out.probeUsage
	}
	handlerutil.WriteJSON(w, http.StatusOK, payload)
}

// parseConnectionProbeData decodes the connection blob, keeping the nested
// providerSpecificData map intact while flattening legacy top-level fields.
func parseConnectionProbeData(raw map[string]any) connectionProbeData {
	var data connectionProbeData
	if encoded, err := json.Marshal(raw); err == nil {
		_ = json.Unmarshal(encoded, &data)
	}
	if data.ProviderSpecificData == nil {
		if psd, ok := raw["providerSpecificData"].(map[string]any); ok {
			data.ProviderSpecificData = psd
		}
	}
	if data.BaseURL == "" {
		data.BaseURL = psdStr(raw, "baseURL")
	}
	return data
}

// testSingleConnection mirrors testSingleConnection(id): resolve the proxy,
// pre-check it, then run the api-key or OAuth probe.
func (h *DashboardHandler) testSingleConnection(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, raw map[string]any, probeChat bool) probeOutcome {
	if conn != nil && providers.IsLocalByDesign(conn.Provider) {
		ctx = proxy.WithAllowLoopback(ctx)
	}
	client, proxyURL, err := h.probeHTTPClient(data, raw)
	if err != nil {
		return probeOutcome{message: err.Error()}
	}
	if proxyURL != "" {
		if err := probeProxyURL(ctx, proxyURL); err != nil {
			return probeOutcome{message: err.Error()}
		}
	}

	var out probeOutcome
	if conn.AuthType == "apikey" || conn.AuthType == "cookie" || conn.AuthType == "compatible" || conn.AuthType == "none" || (conn != nil && providers.KnownProviders[providers.ResolveAlias(conn.Provider)].NoAuth) {
		out = h.probeAPIKeyConnection(ctx, conn, data, raw, client)
	} else {
		out = h.probeOAuthConnectionOpts(ctx, conn, data, client, probeChat)
	}
	// A chat probe was asked for but this provider has no chat lane to
	// exercise: say so instead of letting an auth pass read as chat.
	if probeChat && out.valid && !out.chatTested {
		note := "chat probe not supported for provider " + providers.ResolveAlias(conn.Provider) + "; auth only, chat not tested"
		if out.message == "" {
			out.message = note
			out.noteOnly = true
		} else if !strings.Contains(out.message, note) {
			// A soft-success warning (e.g. grok-cli 402) must not swallow
			// the note, and stays a warning: noteOnly is left as-is so
			// persistProbeResult still records it in lastError.
			out.message += "; " + note
		}
	}
	return out
}

// probeHTTPClient resolves the connection's proxy the way the chat pipeline
// does (proxy pool first, then the legacy per-connection proxy fields) and
// returns the client a probe should dial with plus the proxy URL when it is a
// plain HTTP proxy worth pre-checking. A bound pool with no usable URL is an
// error: falling through would send the stored credential from the host's own
// egress (or through a plaintext fallback) instead of testing the pool.
//
// A relay pool (vercel/cloudflare/deno) is not dialed as an HTTP proxy, so it
// gets a client that points at the relay host and carries the provider in
// x-relay-target/x-relay-path — the same contract the chat pipeline uses. It
// previously returned nil here, which made every "Test Connection" on a
// relayed connection run straight at the provider from the host's own IP.
func (h *DashboardHandler) probeHTTPClient(data connectionProbeData, raw map[string]any) (*http.Client, string, error) {
	poolID := psdStr(data.ProviderSpecificData, "proxyPoolId")
	if poolID == "" {
		poolID = psdStr(raw, "proxyPoolId")
	}

	var proxyURLStr, relaySecret string
	edgeRelay := false
	if poolID != "" {
		if pool, err := h.Repo.GetProxyPool(poolID); err == nil && pool != nil && pool.IsActive {
			proxyURLStr = pool.NextProbeURL()
			if proxyURLStr == "" {
				return nil, "", fmt.Errorf("proxy pool %s has no usable url", poolID)
			}
			edgeRelay = pool.IsEdgeRelay()
			relaySecret = pool.RelaySecret
		}
	}
	if proxyURLStr == "" {
		enabled := data.ConnectionProxyEnabled
		target := data.ConnectionProxyURL
		if !enabled && data.ProviderSpecificData != nil {
			if en, ok := data.ProviderSpecificData["connectionProxyEnabled"].(bool); ok {
				enabled = en
			}
			if u, ok := data.ProviderSpecificData["connectionProxyUrl"].(string); ok {
				target = u
			}
		}
		if enabled && target != "" {
			proxyURLStr = target
		}
	}
	if proxyURLStr == "" {
		return nil, "", nil
	}
	if edgeRelay {
		return newProbeRelayClient(proxyURLStr, probeUpstreamURL(data, raw), relaySecret), "", nil
	}

	parsed, err := url.Parse(proxyURLStr)
	if err != nil {
		// Never echo proxyURLStr: a malformed proxy URL may still carry
		// userinfo credentials.
		return nil, "", fmt.Errorf("invalid proxy url")
	}
	tr := proxy.NewSafeTransport()
	tr.Proxy = http.ProxyURL(parsed)
	return &http.Client{
		Transport:     tr,
		Timeout:       connectionProbeTimeout,
		CheckRedirect: probeRedirectPolicy,
	}, proxyURLStr, nil
}

// probeUpstreamURL is the provider endpoint a probe should be aimed at, from
// whichever field the connection carries. Empty means the provider's registry
// default is in play and the probe's own URL stands.
func probeUpstreamURL(data connectionProbeData, raw map[string]any) string {
	for _, key := range []string{"baseUrl", "baseURL"} {
		if v := psdStr(data.ProviderSpecificData, key); v != "" {
			return v
		}
		if v := psdStr(raw, key); v != "" {
			return v
		}
	}
	if data.ConnectionProxyURL != "" {
		return data.ConnectionProxyURL
	}
	return ""
}

// probeProxyURL pre-checks a proxy before probing through it (upstream runs
// testProxyUrl and marks the connection broken when the proxy itself is down).
func probeProxyURL(ctx context.Context, proxyURLStr string) error {
	parsed, err := url.Parse(proxyURLStr)
	if err != nil {
		return fmt.Errorf("invalid proxy URL format")
	}
	ctx, cancel := context.WithTimeout(ctx, connectionProxyProbeTimeout)
	defer cancel()

	tr := proxy.NewSafeTransport()
	tr.Proxy = http.ProxyURL(parsed)
	client := &http.Client{
		Transport: tr,
		Timeout:   connectionProxyProbeTimeout,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.google.com/generate_204", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("proxy test failed: %s", err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("proxy test failed with status %d", resp.StatusCode)
	}
	return nil
}

// probeAPIKeyConnection ports testApiKeyConnection: compatible nodes plus the
// provider-specific api-key probes. Providers in the registry are delegated to
// validateProviderKey (the shared probe matrix) with the connection's client.
func (h *DashboardHandler) probeAPIKeyConnection(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, raw map[string]any, client *http.Client) probeOutcome {
	if conn.AuthType == "compatible" || strings.HasPrefix(conn.Provider, "openai-compatible-") || strings.HasPrefix(conn.Provider, "anthropic-compatible-") {
		return h.probeCompatibleConnection(ctx, conn, data, raw, client)
	}
	if psdStr(data.ProviderSpecificData, "baseUrl") != "" || psdStr(raw, "baseUrl") != "" || psdStr(raw, "baseURL") != "" {
		return h.probeCompatibleConnection(ctx, conn, data, raw, client)
	}
	if h.Repo != nil {
		if node, _, err := h.Repo.GetProviderNodeByID(conn.Provider); err == nil && node != nil {
			return h.probeCompatibleConnection(ctx, conn, data, raw, client)
		}
	}

	provider := providers.ResolveAlias(conn.Provider)
	cfg, known := providers.KnownProviders[provider]
	if !known {
		if _, ok := oauthProbeConfigs[provider]; ok {
			return h.probeOAuthConnection(ctx, conn, data, client)
		}
		return probeOutcome{message: "Provider test not supported"}
	}

	ctx = withProbeClient(ctx, client)
	psd := data.ProviderSpecificData
	if psd == nil {
		psd = make(map[string]any)
	}
	if data.DefaultModel != "" && psd["defaultModel"] == nil {
		psd["defaultModel"] = data.DefaultModel
	}
	out := validateProviderKey(ctx, provider, cfg, data.APIKey, psd)
	if !out.supported {
		return probeOutcome{message: "Provider test not supported"}
	}
	if out.valid {
		return probeOutcome{valid: true}
	}
	message := out.message
	if message == "" {
		message = "Invalid API key"
	}
	return probeOutcome{message: message}
}

// probeCompatibleConnection ports the compatible branches of
// testApiKeyConnection: GET <base>/models for OpenAI-compatible nodes and a
// minimal POST <base>/v1/messages for Anthropic-compatible nodes (400/529 still
// prove the key was accepted).
func (h *DashboardHandler) probeCompatibleConnection(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, raw map[string]any, client *http.Client) probeOutcome {
	base := psdStr(data.ProviderSpecificData, "baseUrl")
	if base == "" {
		base = psdStr(raw, "baseUrl")
	}
	if base == "" {
		if _, nodeData, err := h.Repo.GetProviderNodeByID(conn.Provider); err == nil && nodeData != nil {
			base = strings.TrimSpace(nodeData.BaseURL)
		}
	}
	base = strings.TrimSuffix(strings.TrimSpace(base), "/")
	if base == "" {
		return probeOutcome{message: "Missing base URL"}
	}

	if strings.HasPrefix(conn.Provider, "anthropic-compatible-") {
		base = strings.TrimSuffix(base, "/messages")
		model := data.DefaultModel
		if model == "" {
			model = psdStr(data.ProviderSpecificData, "assignedModel")
		}
		if model == "" {
			model = AnthropicValidationModel
		}
		body, _ := json.Marshal(map[string]any{
			"model":      model,
			"max_tokens": 1,
			"messages":   []map[string]string{{"role": "user", "content": probeMessageContent}},
		})
		status, _, err := connectionProbeDo(ctx, client, http.MethodPost, anthropicProbeMessagesURL(base), map[string]string{
			"x-api-key":         data.APIKey,
			"anthropic-version": "2023-06-01",
			"content-type":      "application/json",
			"Authorization":     "Bearer " + data.APIKey,
		}, body)
		if err != nil {
			return probeOutcome{message: err.Error()}
		}
		if status == http.StatusTooManyRequests {
			return probeOutcome{status: status, message: "Quota Exhausted (429)"}
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return probeOutcome{status: status, message: "Invalid API key or base URL"}
		}
		return probeOutcome{valid: true}
	}
	// apiType "responses" marks a node whose upstream serves the OpenAI
	// Responses API. /models is optional there, so GET /models proves nothing
	// about the endpoint the operator actually dials — probe /responses
	// directly. 401/403 are the only key faults; every other status proves
	// the key was accepted (400 on a bad model, 404 on a not-yet-live
	// endpoint, 5xx on an upstream blip), mirroring the Anthropic branch.
	if psdStr(data.ProviderSpecificData, "apiType") == "responses" {
		base = strings.TrimSuffix(base, "/responses")
		body, _ := json.Marshal(map[string]any{
			"model":      psdStr(data.ProviderSpecificData, "assignedModel"),
			"max_tokens": 1,
			"input":      probeMessageContent,
		})
		status, _, err := connectionProbeDo(ctx, client, http.MethodPost, base+"/responses", map[string]string{
			"Authorization": "Bearer " + data.APIKey,
			"Content-Type":  "application/json",
		}, body)
		if err != nil {
			return probeOutcome{message: err.Error()}
		}
		if status == http.StatusTooManyRequests {
			return probeOutcome{status: status, message: "Quota Exhausted (429)"}
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return probeOutcome{status: status, message: "Invalid API key or base URL"}
		}
		return probeOutcome{valid: true}
	}
	status, _, err := connectionProbeDo(ctx, client, http.MethodGet, base+"/models", map[string]string{
		"Authorization": "Bearer " + data.APIKey,
	}, nil)
	if err != nil {
		return probeOutcome{message: err.Error()}
	}
	if status == http.StatusTooManyRequests {
		return probeOutcome{status: status, message: "Quota Exhausted (429)"}
	}
	if status < 200 || status >= 300 {
		return probeOutcome{status: status, message: "Invalid API key or base URL"}
	}
	return probeOutcome{valid: true}
}

// anthropicProbeMessagesURL derives the Messages endpoint from a compatible
// node's base URL. Upstream always appends "/v1/messages", which doubles the
// version segment for the "/v1" bases this dashboard stores (its own node modal
// default is https://api.anthropic.com/v1), so bases already ending in /v1 get
// just "/messages".
func anthropicProbeMessagesURL(base string) string {
	if strings.HasSuffix(base, "/v1") {
		return base + "/messages"
	}
	return base + "/v1/messages"
}

// probeOAuthConnection ports testOAuthConnection, including the gemini-cli /
// antigravity cloud-code probe and cline's users/me probe.
func (h *DashboardHandler) probeOAuthConnection(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, client *http.Client) probeOutcome {
	return h.probeOAuthConnectionOpts(ctx, conn, data, client, false)
}

func (h *DashboardHandler) probeOAuthConnectionOpts(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, client *http.Client, probeChat bool) probeOutcome {
	provider := providers.ResolveAlias(conn.Provider)
	cfg, ok := oauthProbeConfigs[provider]
	if !ok {
		token := data.AccessToken
		if token == "" {
			token = data.APIKey
		}
		if token == "" {
			token = data.RefreshToken
		}
		if token != "" {
			return probeOutcome{valid: true}
		}
		return probeOutcome{message: "No access token"}
	}
	if provider == "nous" {
		return h.probeNousOAuth(ctx, conn.ID, cfg, data, client)
	}
	if data.AccessToken == "" && data.APIKey != "" {
		data.AccessToken = data.APIKey
	}
	if data.AccessToken == "" {
		return probeOutcome{message: "No access token"}
	}
	if cfg.tokenExists {
		return probeOutcome{valid: true}
	}
	accessToken := data.AccessToken
	refreshed := false
	var tokens *oauth.TokenResult

	tokenExpired := connectionTokenExpired(provider, data)
	if cfg.refreshable && tokenExpired && data.RefreshToken != "" {
		tokens = h.refreshConnectionToken(ctx, conn.ID, provider, data, client)
		if tokens == nil {
			return probeOutcome{message: "Token expired and refresh failed"}
		}
		accessToken = tokens.AccessToken
		mergeProbeProviderData(&data, tokens)
		refreshed = true
	}

	if provider == "jetbrains" {
		// Inference authenticates with the Grazie license JWT, not the OAuth
		// access token, so the probe must present the same credential.
		if jwt, _ := data.ProviderSpecificData["grazieJwt"].(string); jwt != "" {
			accessToken = jwt
		}
	}

	if cfg.checkExpiry {
		if refreshed {
			return probeOutcome{valid: true, refreshed: true, tokens: tokens}
		}
		if tokenExpired {
			return probeOutcome{message: "Token expired"}
		}
		return probeOutcome{valid: true}
	}

	switch provider {
	case "gemini-cli", "antigravity":
		// finish turns a passed auth probe into the final verdict: the
		// historical auth-only pass, or — only when the operator opted
		// in — one real chat generation on the resolved chat endpoint.
		finish := func(attempt oauthProbeAttempt, token string, wasRefreshed bool, toks *oauth.TokenResult) probeOutcome {
			if !probeChat {
				return probeOutcome{valid: true, refreshed: wasRefreshed, tokens: toks, kind: "auth-loadCodeAssist", noteOnly: true, message: "Auth OK via loadCodeAssist; chat not tested"}
			}
			projectID := chatProbeProjectID(attempt, data)
			if projectID == "" {
				// The chat lane bails without a project ID; probing a
				// made-up default would test a lane chat never sends.
				return probeOutcome{message: "Auth OK via loadCodeAssist but no projectId is known; the chat lane cannot serve without one (chat not tested)", refreshed: wasRefreshed, tokens: toks, kind: "auth-loadCodeAssist-no-project"}
			}
			return probeCloudCodeChat(ctx, client, provider, token, projectID, data, wasRefreshed, toks)
		}
		attempt := probeCloudCodeAssist(ctx, client, provider, accessToken)
		if attempt.valid {
			return finish(attempt, accessToken, refreshed, tokens)
		}
		if attempt.status == http.StatusUnauthorized && cfg.refreshable && !refreshed && data.RefreshToken != "" {
			retryTokens := h.refreshConnectionToken(ctx, conn.ID, provider, data, client)
			if retryTokens == nil || retryTokens.AccessToken == "" {
				return probeOutcome{message: "Token invalid or revoked"}
			}
			retry := probeCloudCodeAssist(ctx, client, provider, retryTokens.AccessToken)
			if retry.valid {
				return finish(retry, retryTokens.AccessToken, true, retryTokens)
			}
			return probeOutcome{message: retry.message, refreshed: true, tokens: retryTokens, kind: "auth-loadCodeAssist"}
		}
		return probeOutcome{message: attempt.message, refreshed: refreshed, tokens: tokens, kind: "auth-loadCodeAssist"}
	case "cline", "clinepass":
		return h.probeCline(ctx, conn.ID, data, client, accessToken, refreshed, tokens)
	case "zed":
		return h.probeZed(ctx, data, client)
	case "freebuff":
		return h.probeFreebuff(ctx, conn, data, client)
	}

	return h.probeOAuthEndpoint(ctx, conn.ID, provider, cfg, client, accessToken, refreshed, tokens, data)
}

// probeOAuthEndpoint runs the generic configured probe plus the 401 retry path.
func (h *DashboardHandler) probeOAuthEndpoint(ctx context.Context, connectionID, provider string, cfg oauthProbeConfig, client *http.Client, accessToken string, refreshed bool, tokens *oauth.TokenResult, data connectionProbeData) probeOutcome {
	attempt := runOAuthProbe(ctx, cfg, client, accessToken, data)
	if attempt.valid {
		return probeOutcome{valid: true, message: attempt.message, refreshed: refreshed, tokens: tokens}
	}
	if attempt.status == http.StatusUnauthorized && cfg.refreshable && !refreshed && data.RefreshToken != "" {
		retryTokens := h.refreshConnectionToken(ctx, connectionID, provider, data, client)
		if retryTokens != nil {
			retryData := data
			mergeProbeProviderData(&retryData, retryTokens)
			retryToken := retryTokens.AccessToken
			if provider == "jetbrains" {
				if jwt, _ := retryData.ProviderSpecificData["grazieJwt"].(string); jwt != "" {
					retryToken = jwt
				}
			}
			retry := runOAuthProbe(ctx, cfg, client, retryToken, retryData)
			return probeOutcome{valid: retry.valid, message: retry.message, refreshed: true, tokens: retryTokens}
		}
		return probeOutcome{message: "Token invalid or revoked"}
	}
	return probeOutcome{message: attempt.message, refreshed: refreshed, tokens: tokens}
}

// mergeProbeProviderData keeps the probe request in sync with provider fields
// minted during a token refresh (JetBrains rotates its Grazie license JWT).
func mergeProbeProviderData(data *connectionProbeData, tokens *oauth.TokenResult) {
	if data == nil || tokens == nil || len(tokens.ProviderSpecificData) == 0 {
		return
	}
	if data.ProviderSpecificData == nil {
		data.ProviderSpecificData = map[string]any{}
	}
	for k, v := range tokens.ProviderSpecificData {
		data.ProviderSpecificData[k] = v
	}
}

// probeCline ports the cline branch: probe users/me, refresh on 401, retry.
func (h *DashboardHandler) probeCline(ctx context.Context, connectionID string, data connectionProbeData, client *http.Client, accessToken string, refreshed bool, tokens *oauth.TokenResult) probeOutcome {
	try := func(token string) probeOutcome {
		// JWT-only workos: prefix (parity with upstream
		// open-sse/shared/clineAuth.js): ClinePass API keys ride plain.
		authVal := strings.TrimSpace(token)
		if !strings.HasPrefix(authVal, "workos:") && isClineWorkOSJWT(authVal) {
			authVal = "workos:" + authVal
		}
		status, _, err := connectionProbeDo(ctx, client, http.MethodGet, clineProbeURL, map[string]string{
			"Authorization": "Bearer " + authVal,
			"Accept":        "application/json",
		}, nil)
		if err != nil {
			return probeOutcome{message: err.Error()}
		}
		switch {
		case status >= 200 && status < 300:
			return probeOutcome{valid: true}
		case status == http.StatusUnauthorized:
			return probeOutcome{message: "Token invalid or revoked", refreshed: refreshed, tokens: tokens}
		case status == http.StatusForbidden:
			return probeOutcome{message: "Access denied", refreshed: refreshed, tokens: tokens}
		default:
			return probeOutcome{message: fmt.Sprintf("API returned %d", status), refreshed: refreshed, tokens: tokens}
		}
	}

	initial := try(accessToken)
	if initial.valid || initial.message != "Token invalid or revoked" || data.RefreshToken == "" {
		return initial
	}
	retryTokens := h.refreshConnectionToken(ctx, connectionID, "cline", data, client)
	if retryTokens == nil || retryTokens.AccessToken == "" {
		return probeOutcome{message: "Token invalid or revoked"}
	}
	out := try(retryTokens.AccessToken)
	out.refreshed = true
	out.tokens = retryTokens
	return out
}

// isClineWorkOSJWT reports whether token looks like a Cline OAuth WorkOS JWT
// (base64url "eyJ…" header + dot). Non-JWT ClinePass API keys ride plain
// Bearer (upstream parity: open-sse/shared/clineAuth.js getClineAccessToken).
func isClineWorkOSJWT(token string) bool {
	if strings.HasPrefix(token, "workos:") || !strings.HasPrefix(token, "eyJ") {
		return false
	}
	dot := strings.IndexByte(token, '.')
	if dot <= 3 {
		return false
	}
	for i := 0; i < dot; i++ {
		c := token[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func (h *DashboardHandler) probeFreebuff(ctx context.Context, conn *models.ProviderConnection, data connectionProbeData, client *http.Client) probeOutcome {
	token := data.AccessToken
	if token == "" {
		token = data.APIKey
	}
	if token == "" {
		token = psdStr(data.ProviderSpecificData, "authToken")
	}
	if token == "" {
		return probeOutcome{message: "No access token"}
	}

	reqURL := "https://www.codebuff.com/api/v1/freebuff/session"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return probeOutcome{message: fmt.Sprintf("create probe request failed: %v", err)}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "codebuff-cli/0.0.138")
	req.Header.Set("Accept", "application/json")

	resp, err := executor.DoFreebuffHTTP(ctx, client, req)
	if err != nil {
		return probeOutcome{message: fmt.Sprintf("connection failed: %v", err)}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound {
		return probeOutcome{valid: true}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return probeOutcome{message: "Invalid token or expired"}
	}
	if resp.StatusCode == http.StatusForbidden {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var refusal struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(bytes.TrimSpace(body), &refusal)
		if strings.ToLower(strings.TrimSpace(refusal.Status)) == "banned" {
			return probeOutcome{message: "Account banned"}
		}
		return probeOutcome{valid: true, message: "Region flagged: country not allowed"}
	}
	return probeOutcome{valid: true}
}

// oauthProbeAttempt is one classified probe answer.
type oauthProbeAttempt struct {
	valid   bool
	status  int
	message string
	// projectID is the cloudaicompanionProject loadCodeAssist returned,
	// when it returned one; the chat probe needs it for its envelope.
	projectID string
}

// runOAuthProbe performs the configured request and classifies the answer the
// way upstream's classifyOAuthProbeResult does. data carries the connection's
// stored fields; the codex backend rejects requests without the account
// header, so the probe must send it exactly like the request path does
// (ForwardCodex) — otherwise a healthy connection always probes "invalid".
func runOAuthProbe(ctx context.Context, cfg oauthProbeConfig, client *http.Client, accessToken string, data connectionProbeData) oauthProbeAttempt {
	target := cfg.url
	if cfg.buildURL != nil {
		target = cfg.buildURL(accessToken)
	}
	if target == "" {
		return oauthProbeAttempt{message: "Provider test not supported"}
	}
	if cfg.method == "" {
		cfg.method = http.MethodGet
	}

	headers := map[string]string{}
	for k, v := range cfg.extraHeaders {
		headers[k] = v
	}
	if accountID, _ := data.ProviderSpecificData["chatgptAccountId"].(string); accountID != "" {
		headers["chatgpt-account-id"] = accountID
	}
	if !cfg.noAuth {
		header := cfg.authHeader
		if header == "" {
			header = "Authorization"
		}
		headers[header] = cfg.authPrefix + accessToken
	}

	var body []byte
	if cfg.body != "" {
		body = []byte(cfg.body)
	}
	status, response, err := connectionProbeDo(ctx, client, cfg.method, target, headers, body)
	if err != nil {
		return oauthProbeAttempt{message: err.Error()}
	}
	attempt := classifyOAuthProbe(status, cfg)
	if !attempt.valid {
		if detail := providerErrorDetail(response, accessToken, data.APIKey, data.AccessToken, data.RefreshToken); detail != "" {
			attempt.message = detail
		}
	}
	return attempt
}

// classifyOAuthProbe ports classifyOAuthProbeResult.
func classifyOAuthProbe(status int, cfg oauthProbeConfig) oauthProbeAttempt {
	ok := status >= 200 && status < 300
	accepted := ok
	for _, s := range cfg.acceptStatuses {
		if s == status {
			accepted = true
			break
		}
	}
	if !accepted {
		switch status {
		case http.StatusUnauthorized:
			return oauthProbeAttempt{status: status, message: "Token invalid or revoked"}
		case http.StatusForbidden:
			return oauthProbeAttempt{status: status, message: "Access denied"}
		default:
			return oauthProbeAttempt{status: status, message: fmt.Sprintf("API returned %d", status)}
		}
	}
	// Soft success only when the provider configured a message for this status
	// (e.g. Grok CLI 402 spending limit): valid, but with a warning.
	if !ok {
		if message, exists := cfg.softFailMessage[status]; exists {
			return oauthProbeAttempt{valid: true, status: status, message: message}
		}
	}
	return oauthProbeAttempt{valid: true, status: status}
}

// probeCloudCodeAssist ports probeCloudCodeAssistAccess.
func probeCloudCodeAssist(ctx context.Context, client *http.Client, provider, accessToken string) oauthProbeAttempt {
	userAgent := "google-api-nodejs-client/9.15.1 gemini-cli/0.34.0"
	if provider == "antigravity" {
		userAgent = "google-api-nodejs-client/9.15.1 vscode-antigravity/1.107.0"
	}
	status, body, err := connectionProbeDo(ctx, client, http.MethodPost, cloudCodeAssistProbeURL, map[string]string{
		"Authorization": "Bearer " + accessToken,
		"Content-Type":  "application/json",
		"User-Agent":    userAgent,
	}, []byte(cloudCodeAssistProbeBody))
	if err != nil {
		return oauthProbeAttempt{message: err.Error()}
	}
	if status >= 200 && status < 300 {
		attempt := oauthProbeAttempt{valid: true, status: status}
		var parsed map[string]any
		if err := json.Unmarshal(body, &parsed); err == nil {
			attempt.projectID = antigravityProjectID(parsed["cloudaicompanionProject"])
		}
		return attempt
	}
	return oauthProbeAttempt{status: status, message: probeProviderErrorMessage(body, fmt.Sprintf("API returned %d", status))}
}

// chatProbeProjectID resolves the project the chat envelope carries: the
// stored top-level projectId first — that is the copy the chat lane sends
// and the copy a refresh persists — else the one loadCodeAssist just
// discovered. providerSpecificData.projectId is not consulted: a nested
// copy must not send the probe to a project the stored connection does
// not name. There is no default: chat bails without a project ID, so
// inventing one would probe a lane that never serves. The probe never
// onboards — provisioning is a side effect a test button must not have.
func chatProbeProjectID(attempt oauthProbeAttempt, data connectionProbeData) string {
	if data.ProjectID != "" {
		return data.ProjectID
	}
	return attempt.projectID
}

// chatProbeModels is the cheapest entitled flash tier per Cloud Code
// provider. The tiers are not interchangeable: gemini-3.7-flash-low is an
// Antigravity catalogue row, gemini-cli's catalogue carries
// gemini-3-flash-preview instead.
var chatProbeModels = map[string]string{
	"antigravity": "gemini-3.7-flash-low",
	"gemini-cli":  "gemini-3-flash-preview",
}

// chatProbeTarget derives the generation endpoint for one connection the
// way the chat lane does (proxy.ForwardGemini): the connection's baseUrl
// override (top-level, else providerSpecificData.baseUrl) wins, else the
// provider registry BaseURL; any version segment from "/v1" on is cut
// because the probe appends its own "/v1internal:generateContent" — so
// gemini-cli's ".../v1internal" registry base and an operator's ".../v1"
// override both land on the same shape. The returned host is the label
// for the resolved endpoint, never a fixed daily host.
func chatProbeTarget(provider string, data connectionProbeData) (model, targetURL, host string) {
	model = chatProbeModels[provider]
	base := strings.TrimSpace(data.BaseURL)
	if base == "" {
		base = strings.TrimSpace(psdStr(data.ProviderSpecificData, "baseUrl"))
	}
	if base == "" {
		base = providers.KnownProviders[provider].BaseURL
	}
	base = strings.TrimRight(base, "/")
	if idx := strings.Index(base, "/v1"); idx != -1 {
		base = base[:idx]
	}
	targetURL = base + "/v1internal:generateContent"
	host = base
	if parsed, err := url.Parse(targetURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	return model, targetURL, host
}

// chatProbeClient resolves the client the generation runs on and marks it
// no-direct-replay: a generation is not idempotent and carries the stored
// credential, so a proxy refusal must surface instead of replaying the
// request from the host's own IP (connectionProbeDo's ambient fallback).
// A nil client resolves to the guarded default probe client, and a nil
// Transport (http.Client's "use DefaultTransport" spelling) is resolved
// before wrapping — ForbidDirectReplay would otherwise wrap a nil
// RoundTripper and panic on the first dial.
func chatProbeClient(client *http.Client) *http.Client {
	if client == nil {
		client = defaultProbeClient
	}
	if client.Transport == nil {
		transport := http.DefaultTransport
		if defaultProbeClient != nil && defaultProbeClient.Transport != nil {
			transport = defaultProbeClient.Transport
		}
		clone := *client
		clone.Transport = transport
		client = &clone
	}
	return proxy.ForbidDirectReplay(client)
}

// probeCloudCodeChat runs the opt-in chat probe: exactly one
// generateContent on the connection's resolved chat endpoint, cheapest
// flash tier for the provider, "Hi" in and maxOutputTokens=1 out,
// wrapped in the same Antigravity envelope the chat lane sends
// (translator.WrapForAntigravity). The verdict is scoped to that
// model/host in every message — a pass proves the lane serves chat, not
// that every model's quota bucket is healthy.
func probeCloudCodeChat(ctx context.Context, client *http.Client, provider, accessToken, projectID string, data connectionProbeData, refreshed bool, tokens *oauth.TokenResult) probeOutcome {
	model, targetURL, host := chatProbeTarget(provider, data)
	base := probeOutcome{
		refreshed: refreshed, tokens: tokens, kind: "chat", chatTested: true,
		servingProvider: provider, probeModel: model, probeHost: host,
	}
	geminiBody, _ := json.Marshal(map[string]any{
		"contents": []map[string]any{
			{"role": "user", "parts": []map[string]string{{"text": "Hi"}}},
		},
		"generationConfig": map[string]any{"maxOutputTokens": 1, "temperature": 0},
	})
	wrapped, err := translator.WrapForAntigravity(geminiBody, projectID, model)
	if err != nil {
		base.message = fmt.Sprintf("Chat probe could not build request for %s %s: %s", provider, model, err.Error())
		return base
	}
	status, body, err := connectionProbeDo(ctx, chatProbeClient(client), http.MethodPost, targetURL, map[string]string{
		"Authorization": "Bearer " + accessToken,
		"Content-Type":  "application/json",
		"User-Agent":    providers.AntigravityCLIUserAgent,
	}, wrapped)
	if err != nil {
		base.message = fmt.Sprintf("Chat probe failed for %s %s on %s: %s", provider, model, host, err.Error())
		return base
	}
	base.status = status
	if status < 200 || status >= 300 {
		detail := probeProviderErrorMessage(body, fmt.Sprintf("API returned %d", status))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		base.message = fmt.Sprintf("Chat probe failed for %s %s on %s: HTTP %d %s (auth OK via loadCodeAssist)", provider, model, host, status, detail)
		return base
	}
	base.valid = true
	base.noteOnly = true
	base.message = fmt.Sprintf("Chat OK via %s %s on %s (1-token probe; other models not tested)", provider, model, host)
	var envelope struct {
		Response struct {
			UsageMetadata map[string]any `json:"usageMetadata"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && len(envelope.Response.UsageMetadata) > 0 {
		base.probeUsage = envelope.Response.UsageMetadata
	}
	return base
}

// probeProviderErrorMessage ports parseProviderErrorMessage.
func probeProviderErrorMessage(body []byte, fallback string) string {
	if len(body) == 0 {
		return fallback
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err == nil {
		if message := providerErrorMessage(parsed); message != "" {
			return message
		}
	}
	if trimmed := strings.TrimSpace(string(body)); trimmed != "" {
		return trimmed
	}
	return fallback
}

// refreshConnectionToken refreshes a connection's OAuth token through the
// shared refresher registry, holding a per-connection lock so two callers
// can never race the same refresh token. A nil result means "cannot refresh",
// which the callers surface exactly like upstream's failed refresh.
func (h *DashboardHandler) refreshConnectionToken(ctx context.Context, connectionID, provider string, data connectionProbeData, client *http.Client) *oauth.TokenResult {
	if data.RefreshToken == "" {
		return nil
	}
	if client == nil {
		client = &http.Client{Timeout: connectionProbeTimeout}
	}
	var result *oauth.TokenResult
	err := oauth.WithRefreshLock(connectionID, func() error {
		res, err := oauth.Refresh(ctx, &oauth.Params{
			Client:               client,
			Provider:             providers.ResolveAlias(provider),
			RefreshToken:         data.RefreshToken,
			AccessToken:          data.AccessToken,
			ProviderSpecificData: oauth.StringMap(data.ProviderSpecificData),
		})
		if err != nil || res == nil || res.AccessToken == "" {
			return err
		}
		result = res
		return nil
	})
	if err != nil || result == nil {
		return nil
	}
	return result
}

// connectionTokenExpired mirrors shouldRefreshCredentials' expiresAt window.
// An absent/unknown expiresAt means "not expired" (upstream returns false).
func connectionTokenExpired(provider string, data connectionProbeData) bool {
	if data.ExpiresAt == "" {
		return false
	}
	expiresAt, err := time.Parse(time.RFC3339, data.ExpiresAt)
	if err != nil {
		return false
	}
	return time.Now().After(expiresAt.Add(-providers.RefreshLead(provider)))
}

// persistProbeResult writes the probe outcome back to the connection row:
// testStatus, lastError/lastErrorAt and any refreshed credentials.
func (h *DashboardHandler) persistProbeResult(conn *models.ProviderConnection, raw map[string]any, out probeOutcome) {
	if out.valid {
		raw["testStatus"] = "active"
		raw["errorCode"] = nil
		if out.message != "" && !out.noteOnly {
			// Soft success (e.g. grok-cli 402): keep the connection active and
			// surface the message as a warning, like upstream.
			raw["lastError"] = out.message
			raw["lastErrorAt"] = time.Now().UTC().Format(time.RFC3339)
		} else {
			raw["lastError"] = nil
			raw["lastErrorAt"] = nil
		}
	} else if out.message == "Provider test not supported" {
		// Do not mark connection as broken in DB when probe is unsupported
		if curStatus, _ := raw["testStatus"].(string); curStatus == "" || curStatus == "error" {
			raw["testStatus"] = "active"
		}
		if curErr, _ := raw["lastError"].(string); curErr == "Provider test not supported" {
			raw["lastError"] = nil
			raw["lastErrorAt"] = nil
			raw["errorCode"] = nil
		}
	} else {
		raw["testStatus"] = "error"
		raw["lastError"] = out.message
		raw["lastErrorAt"] = time.Now().UTC().Format(time.RFC3339)
		if out.status > 0 {
			raw["errorCode"] = out.status
		} else {
			// No HTTP status this time: a previous probe's code must
			// not stay attached to the new error.
			raw["errorCode"] = nil
		}
	}

	if out.refreshed && out.tokens != nil {
		if out.tokens.AccessToken != "" {
			prevAccess, _ := raw["accessToken"].(string)
			oauth.SyncMirroredAPIKey(raw, conn.Provider, prevAccess, out.tokens.AccessToken)
			raw["accessToken"] = out.tokens.AccessToken
		}
		if out.tokens.RefreshToken != "" {
			raw["refreshToken"] = out.tokens.RefreshToken
		}
		if out.tokens.ProjectID != "" {
			raw["projectId"] = out.tokens.ProjectID
		}
		if out.tokens.APIKey != "" {
			raw["apiKey"] = out.tokens.APIKey
		}
		if out.tokens.ExpiresIn > 0 {
			raw["expiresIn"] = out.tokens.ExpiresIn
			raw["expiresAt"] = time.Now().Add(time.Duration(out.tokens.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
		}
		oauth.MergeProviderSpecificData(raw, out.tokens.ProviderSpecificData)
	}

	encoded, err := json.Marshal(raw)
	if err != nil {
		return
	}
	_ = h.Repo.UpdateConnectionData(conn.ID, string(encoded))
}
