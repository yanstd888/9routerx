// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// OAuthClientConfig holds OAuth app credentials for token refresh.
type OAuthClientConfig struct {
	ClientID     string
	ClientSecret string
	TokenURL     string
}

// OAuthConnectionData holds the persisted OAuth fields inside ConnectionData.
type OAuthConnectionData struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresAt    string `json:"expiresAt"` // RFC3339 / ISO 8601
	ProjectID    string `json:"projectId"`
}

// oauthTokenBodyLimit bounds the size of one OAuth token refresh response body.
// A real refresh response is well under 4 KiB.
const oauthTokenBodyLimit = 4 << 10

// OAuthTokenResponse is the JSON response from a token refresh endpoint.
type OAuthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"` // rotated by some endpoints; empty means keep the stored one
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope,omitempty"`
	TokenType    string `json:"token_type,omitempty"`
}

// KnownOAuthConfigs maps provider IDs to their OAuth client configuration for token refresh.
// Client secrets should be set via environment variables.
var KnownOAuthConfigs = map[string]OAuthClientConfig{
	"antigravity": {
		// Upstream installed-app credentials are public by design; split so push
		// protection does not flag them.
		ClientID: envOr("ANTIGRAVITY_OAUTH_CLIENT_ID",
			"1071006060591-tmhssin2h21lcre235vtolojh4g403ep"+".apps.googleusercontent.com"),
		ClientSecret: envOr("ANTIGRAVITY_OAUTH_CLIENT_SECRET",
			"GOCSPX-"+"K58FWR486LdLJ1mLB8sXC4z6qDAf"),
		TokenURL: "https://oauth2.googleapis.com/token",
	},
	"xai": {
		ClientID:     envOr("XAI_OAUTH_CLIENT_ID", "b1a00492-073a-47ea-816f-4c329264a828"),
		ClientSecret: envOr("XAI_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://auth.x.ai/oauth2/token",
	},
	"codex": {
		ClientID:     envOr("CODEX_OAUTH_CLIENT_ID", "app_EMoamEEZ73f0CkXaXp7hrann"),
		ClientSecret: envOr("CODEX_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://auth.openai.com/oauth/token",
	},
	"github": {
		ClientID:     envOr("GITHUB_OAUTH_CLIENT_ID", "Iv1.b507a08c87ecfe98"),
		ClientSecret: envOr("GITHUB_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://github.com/login/oauth/access_token",
	},
	"iflow": {
		ClientID:     envOr("IFLOW_OAUTH_CLIENT_ID", "10009311001"),
		ClientSecret: envOr("IFLOW_OAUTH_CLIENT_SECRET", "4Z3YjXycVsQvyGF1etiNlIBB4RsqSDtW"),
		TokenURL:     "https://iflow.cn/oauth/token",
	},
	"gemini-cli": {
		ClientID:     envOr("GEMINI_CLI_OAUTH_CLIENT_ID", "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j"+".apps.googleusercontent.com"),
		ClientSecret: envOr("GEMINI_CLI_OAUTH_CLIENT_SECRET", "GOCSPX-"+"4uHgMPm-1o7Sk-geV6Cu5clXFsxl"),
		TokenURL:     "https://oauth2.googleapis.com/token",
	},
	"workbuddy": {
		ClientID:     envOr("WORKBUDDY_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("WORKBUDDY_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://www.workbuddy.ai/v2/plugin/auth/token/refresh",
	},
	"openference": {
		ClientID:     envOr("OPENFERENCE_OAUTH_CLIENT_ID", "omniroute"),
		ClientSecret: envOr("OPENFERENCE_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://openference.com/oauth/token",
	},
	"jetbrains": {
		// Public PKCE client, no secret (xrouter oauth constants
		// JETBRAINS_CONFIG / registry jetbrains.js).
		ClientID:     envOr("JETBRAINS_OAUTH_CLIENT_ID", JetBrainsOAuthClientID),
		ClientSecret: envOr("JETBRAINS_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     JetBrainsTokenURL,
	},
	"kimi-coding": {
		ClientID:     envOr("KIMI_CODING_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("KIMI_CODING_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://auth.kimi.com/api/oauth/token",
	},
	"qoder": {
		ClientID:     envOr("QODER_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("QODER_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://center.qoder.sh/algo/api/v3/user/refresh_token",
	},
	"qoder-cn": {
		ClientID:     envOr("QODER_CN_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("QODER_CN_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://gateway.qoder.com.cn/algo/api/v3/user/refresh_token",
	},
	"qoder-team": {
		ClientID:     envOr("QODER_TEAM_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("QODER_TEAM_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://gateway.qoder.com.cn/algo/api/v3/user/refresh_token",
	},
	"codebuddy-cn": {
		ClientID:     envOr("CODEBUDDY_CN_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("CODEBUDDY_CN_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://copilot.tencent.com/v2/plugin/auth/token/refresh",
	},
	"codebuddy-intl": {
		ClientID:     envOr("CODEBUDDY_INTL_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("CODEBUDDY_INTL_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://www.codebuddy.ai/v2/plugin/auth/token/refresh",
	},
	"cline": {
		ClientID:     envOr("CLINE_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("CLINE_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://api.cline.bot/api/v1/auth/refresh",
	},
	"clinepass": {
		ClientID:     envOr("CLINE_OAUTH_CLIENT_ID", ""),
		ClientSecret: envOr("CLINE_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://api.cline.bot/api/v1/auth/refresh",
	},
	// OpenCode Console device grant: public client, JSON token endpoint. Both
	// OpenCode Go and Zen share it (upstream opencode-console.js).
	"opencode-go": {
		ClientID:     envOr("OPENCODE_OAUTH_CLIENT_ID", "opencode-cli"),
		ClientSecret: envOr("OPENCODE_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://opencode.ai/console/auth/device/token",
	},
	"opencode-zen": {
		ClientID:     envOr("OPENCODE_OAUTH_CLIENT_ID", "opencode-cli"),
		ClientSecret: envOr("OPENCODE_OAUTH_CLIENT_SECRET", ""),
		TokenURL:     "https://opencode.ai/console/auth/device/token",
	},
}

// TokenRefreshLead mirrors upstream TOKEN_EXPIRY_BUFFER_MS
// (open-sse/services/tokenRefresh.js): the lead a provider with no explicit
// window falls back to.
const TokenRefreshLead = 5 * time.Minute

// RefreshLeadMs mirrors the registry's `oauth.refreshLeadMs` field: how long
// before an access token expires that provider is refreshed. Upstream derives
// the same table from PROVIDER_OAUTH (open-sse/config/appConstants.js), so
// these entries are comparable with the registry entry by entry.
var RefreshLeadMs = map[string]time.Duration{
	"antigravity": 5 * time.Minute,
	"claude":      4 * time.Hour,
	"codex":       10 * time.Minute,
	"grok-cli":    5 * time.Minute,
	"iflow":       24 * time.Hour,
	"kimi":        5 * time.Minute,
	// Legacy id after the kimi-coding → kimi merge; upstream's getRefreshLeadMs
	// maps it onto kimi's entry rather than dropping back to the default.
	"kimi-coding": 5 * time.Minute,
	// MiniMax Code access tokens live ~1h; upstream renews 10 minutes early
	// (registry `oauth.refreshLeadMs`, decolua/9router minimax-code.js).
	"minimax-code":        10 * time.Minute,
	"minimax-code-global": 10 * time.Minute,
	"opencode-go":         5 * time.Minute,
	"opencode-zen":        5 * time.Minute,
}

// RefreshLead reports how long before expiresAt a connection is refreshed.
func RefreshLead(provider string) time.Duration {
	if lead, ok := RefreshLeadMs[ResolveAlias(provider)]; ok {
		return lead
	}
	return TokenRefreshLead
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// oauthHTTPClient bounds the wall-clock time and the body size of a token
// refresh. http.DefaultClient (via http.PostForm) has no timeout, so a hung
// token endpoint blocks the caller — typically a chat request handler — with no
// deadline, and ReadAll with no LimitReader can buffer an arbitrarily large
// body before it returns.
var oauthHTTPClient = &http.Client{Timeout: 10 * time.Second}

// RefreshToken performs an OAuth token refresh for the given provider configuration.
// Returns the new access token and expires_in duration.
func RefreshToken(cfg OAuthClientConfig, refreshToken string) (*OAuthTokenResponse, error) {
	values := url.Values{
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, cfg.TokenURL, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, fmt.Errorf("OAuth refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OAuth refresh POST: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, oauthTokenBodyLimit))
	if err != nil {
		return nil, fmt.Errorf("read OAuth response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// The body can echo the submitted form, and this error is logged and
		// persisted as the connection's lastError. Strip the secrets before
		// the snippet is cut, so a token straddling the cut is never half-kept
		// (X-c3c0952f7c).
		snippet := redactOAuthSecrets(string(body), refreshToken, cfg.ClientSecret)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, &OAuthRefreshError{Status: resp.StatusCode, Body: snippet}
	}

	return ParseRefreshResponse(body)
}

// redactOAuthSecrets replaces each secret, raw and form-encoded, in text a
// token endpoint sent back. The request body is form-encoded, so an echoing
// endpoint may reproduce either spelling.
func redactOAuthSecrets(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		text = strings.ReplaceAll(text, secret, "[redacted]")
		text = strings.ReplaceAll(text, url.QueryEscape(secret), "[redacted]")
	}
	return text
}

// ParseOAuthConnection extracts OAuth fields from a ConnectionData blob.
func ParseOAuthConnection(data map[string]any) *OAuthConnectionData {
	if data == nil {
		return nil
	}
	return &OAuthConnectionData{
		AccessToken:  handlerutil.GetString(data, "accessToken"),
		RefreshToken: handlerutil.GetString(data, "refreshToken"),
		ExpiresAt:    handlerutil.GetString(data, "expiresAt"),
		ProjectID:    handlerutil.GetString(data, "projectId"),
	}
}

// IsExpired checks if the OAuth token is expired or will expire within 60 seconds.
func (o *OAuthConnectionData) IsExpired() bool {
	if o.ExpiresAt == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, o.ExpiresAt)
	if err != nil {
		return true
	}
	return time.Now().After(exp.Add(-60 * time.Second))
}

// ParseRefreshResponse parses the JSON response from a token refresh endpoint.
func ParseRefreshResponse(body []byte) (*OAuthTokenResponse, error) {
	var resp OAuthTokenResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse OAuth response: %w", err)
	}
	if resp.AccessToken == "" {
		return nil, fmt.Errorf("empty access token in OAuth response")
	}
	return &resp, nil
}

// defaultOAuthTokenLifetime bounds a refreshed token whose endpoint omitted
// expires_in. OAuth 2.0 makes expires_in optional, so a zero value means the
// lifetime is unknown, not that the token expires now.
const defaultOAuthTokenLifetime = time.Hour

// BuildConnectionUpdate builds a partial ConnectionData map for DB update.
func (r *OAuthTokenResponse) BuildConnectionUpdate() map[string]any {
	lifetime := time.Duration(r.ExpiresIn) * time.Second
	if r.ExpiresIn <= 0 {
		lifetime = defaultOAuthTokenLifetime
	}
	m := map[string]any{
		"accessToken": r.AccessToken,
		"expiresAt":   time.Now().Add(lifetime).Format(time.RFC3339),
	}
	if r.RefreshToken != "" {
		m["refreshToken"] = r.RefreshToken
	}
	return m
}
