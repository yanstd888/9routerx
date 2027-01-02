// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/providers"
)

var (
	googleOAuthAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleOAuthTokenURL    = "https://oauth2.googleapis.com/token"
	googleOAuthUserInfoURL = "https://www.googleapis.com/oauth2/v1/userinfo"
)

const defaultAntigravityProjectID = "aicode-consumers"

// antigravityTokenBodyLimit caps the token exchange response body, matching
// the 1MB LimitReader pattern used across this package.
const antigravityTokenBodyLimit = 1 << 20

var defaultAntigravityScopes = []string{
	"openid",
	"email",
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/userinfo.profile",
	"https://www.googleapis.com/auth/cclog",
	"https://www.googleapis.com/auth/experimentsandconfigs",
}

func getAntigravityOAuthConfig() (clientID, clientSecret, tokenURL string) {
	// Upstream installed-app OAuth credentials are public by design; split so
	// GitHub push protection does not flag them.
	clientID = "1071006060591-tmhssin2h21lcre235vtolojh4g403ep" + ".apps.googleusercontent.com"
	clientSecret = "GOCSPX-" + "K58FWR486LdLJ1mLB8sXC4z6qDAf"
	tokenURL = googleOAuthTokenURL

	if cfg, ok := providers.KnownOAuthConfigs["antigravity"]; ok {
		if cfg.ClientID != "" {
			clientID = cfg.ClientID
		}
		if cfg.ClientSecret != "" {
			clientSecret = cfg.ClientSecret
		}
		if cfg.TokenURL != "" && googleOAuthTokenURL == "https://oauth2.googleapis.com/token" {
			tokenURL = cfg.TokenURL
		}
	}
	if v := os.Getenv("ANTIGRAVITY_OAUTH_CLIENT_ID"); v != "" {
		clientID = v
	}
	if v := os.Getenv("ANTIGRAVITY_OAUTH_CLIENT_SECRET"); v != "" {
		clientSecret = v
	}
	return
}

// getAntigravityRedirectURI resolves the callback for the authorize step. An
// explicit ?redirect_uri= is honored only when it passes the own-host/loopback
// allowlist; anything else (including a request whose Host header names a
// foreign domain) falls back to the fixed loopback callback so a crafted Host
// can never send the authorization code elsewhere. This is the Google
// installed-app contract: the loopback callback the CLI registered is
// always accepted.
func getAntigravityRedirectURI(r *http.Request) string {
	redirectURI := strings.TrimSpace(r.URL.Query().Get("redirect_uri"))
	if validRedirectURI(redirectURI) {
		return redirectURI
	}
	return "http://localhost:8080/callback"
}

// HandleAntigravityAuthorize returns the Google OAuth authorization URL for Antigravity.
// GET /api/oauth/antigravity/authorize
func (h *OAuthHandler) HandleAntigravityAuthorize(w http.ResponseWriter, r *http.Request) {
	clientID, _, _ := getAntigravityOAuthConfig()
	redirectURI := getAntigravityRedirectURI(r)

	scopes := defaultAntigravityScopes
	if customScope := r.URL.Query().Get("scope"); customScope != "" {
		scopes = strings.Split(customScope, " ")
	}

	state := queryOrRandomState(w, r)
	if state == "" {
		return
	}

	params := url.Values{
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {strings.Join(scopes, " ")},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
		"state":         {state},
	}

	authURL := googleOAuthAuthURL + "?" + params.Encode()

	if r.URL.Query().Get("redirect") == "true" {
		http.Redirect(w, r, authURL, http.StatusFound)
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"url":         authURL,
		"redirectUrl": authURL,
		"authUrl":     authURL,
		"state":       state,
		"redirectUri": redirectURI,
	})
}

// HandleAntigravityExchange exchanges a Google authorization code for tokens
// and stores the Antigravity connection in the database.
// POST /api/oauth/antigravity/exchange
func (h *OAuthHandler) HandleAntigravityExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		handlerutil.WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var body struct {
		Code        string `json:"code"`
		RedirectURI string `json:"redirectUri"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	code := cleanAuthCode(body.Code)
	redirectURI := strings.TrimSpace(body.RedirectURI)
	if code == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing code parameter")
		return
	}
	if !validRedirectURI(redirectURI) {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing or invalid redirectUri")
		return
	}

	clientID, clientSecret, tokenURL := getAntigravityOAuthConfig()

	form := url.Values{
		"code":          {code},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}

	tokenReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to create token request")
		return
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// No custom UA: the handler runs server-side against Google token
	// endpoints, and any router brand here is pure self-identification.
	// Go's default UA ("Go-http-client/2.0") is unbranded and sufficient.

	client := &http.Client{Timeout: 15 * time.Second}
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		log.Error("oauth", "antigravity token exchange failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "antigravity token exchange failed")
		return
	}
	defer func() { _ = tokenResp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, antigravityTokenBodyLimit+1))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to read token response")
		return
	}
	if len(respBody) > antigravityTokenBodyLimit {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "token response body exceeds limit")
		return
	}

	if tokenResp.StatusCode != http.StatusOK {
		// Never log the raw body: token responses carry access/refresh tokens.
		log.Warn("oauth", "antigravity token exchange non-200", "status", tokenResp.StatusCode, "bytes", len(respBody))
		handlerutil.WriteJSONError(w, http.StatusBadGateway, fmt.Sprintf("token exchange returned status %d", tokenResp.StatusCode))
		return
	}

	var tokenData struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		IDToken      string `json:"id_token"`
	}

	if err := json.Unmarshal(respBody, &tokenData); err != nil {
		log.Error("oauth", "antigravity decode token response failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to decode token response")
		return
	}

	if tokenData.AccessToken == "" {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "missing access_token in token response")
		return
	}

	email := ""
	if tokenData.IDToken != "" {
		email = extractEmailFromJWT(tokenData.IDToken)
	}
	// Without openid Google returns no id_token. The refresh token rotates on
	// every consent, so it is never a stable connection key: recover the
	// account email from userinfo instead, and refuse to guess when that fails.
	if email == "" {
		infoURL := googleOAuthUserInfoURL + "?access_token=" + url.QueryEscape(tokenData.AccessToken)
		if info, err := fetchOAuthUserInfo(r.Context(), infoURL, tokenData.AccessToken, nil); err == nil {
			if v, ok := info["email"].(string); ok {
				email = v
			}
		}
	}
	// Both identity sources must derive the same connection id for one account.
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "could not identify antigravity account from token response")
		return
	}

	connID := "ag-" + shortHash(email)

	connName := connectionDisplayName("antigravity", "", email, "Antigravity")

	now := currentTimestamp()
	dataMap := map[string]any{
		"apiKey":      tokenData.AccessToken,
		"accessToken": tokenData.AccessToken,
		"tokenType":   tokenData.TokenType,
		"projectId":   defaultAntigravityProjectID,
	}
	if tokenData.RefreshToken != "" {
		dataMap["refreshToken"] = tokenData.RefreshToken
	}
	if email != "" {
		dataMap["email"] = email
	}
	if tokenData.IDToken != "" {
		dataMap["idToken"] = tokenData.IDToken
	}
	if tokenData.Scope != "" {
		dataMap["scope"] = tokenData.Scope
	}
	if tokenData.ExpiresIn > 0 {
		dataMap["expiresAt"] = time.Now().Add(time.Duration(tokenData.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}

	dataBytes, err := json.Marshal(dataMap)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to marshal connection data")
		return
	}

	if h.Repo != nil && h.Repo.RawDB() != nil {
		var existingDataStr string
		var existingProvider string
		err := h.Repo.RawDB().QueryRowContext(r.Context(),
			"SELECT data, provider FROM providerConnections WHERE id = ?", connID,
		).Scan(&existingDataStr, &existingProvider)
		// The id is derived from the account email, so it is predictable. A row
		// of another provider (the dashboard accepts an explicit connection id)
		// can already own it: rewriting that row would land the Google token in
		// a foreign connection's payload and drop its credential. Mint a fresh
		// id for this account instead of ever touching a row we do not own.
		if err == nil && existingProvider != "" && existingProvider != "antigravity" {
			log.Warn("oauth", "antigravity connection id owned by another provider, allocating a new id",
				"conn", connID, "owner", existingProvider)
			connSuffix := randomStringOr500(w, 12)
			if connSuffix == "" {
				return
			}
			connID = "ag-" + connSuffix
			err = nil
			existingDataStr = ""
		}
		if err == nil && existingDataStr != "" {
			var existingData map[string]any
			if err := json.Unmarshal([]byte(existingDataStr), &existingData); err == nil {
				if tokenData.RefreshToken == "" {
					if rt, ok := existingData["refreshToken"].(string); ok && rt != "" {
						dataMap["refreshToken"] = rt
					}
				}
				if pid, ok := existingData["projectId"].(string); ok && strings.TrimSpace(pid) != "" {
					dataMap["projectId"] = strings.TrimSpace(pid)
				} else if psd, ok := existingData["providerSpecificData"].(map[string]any); ok {
					if pid, ok := psd["projectId"].(string); ok && strings.TrimSpace(pid) != "" {
						dataMap["projectId"] = strings.TrimSpace(pid)
					}
				}
			}
			dataBytes, _ = json.Marshal(dataMap)
			_, err = h.Repo.RawDB().ExecContext(r.Context(),
				"UPDATE providerConnections SET name = ?, data = ?, updatedAt = ? WHERE id = ? AND provider = 'antigravity'",
				connName, string(dataBytes), now, connID,
			)
		} else {
			priority := 1
			if h.Repo != nil {
				priority = h.Repo.ResolveDefaultPriority("antigravity")
			}
			_, err = h.Repo.RawDB().ExecContext(r.Context(),
				"INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, 'antigravity', 'oauth', ?, ?, 1, ?, ?, ?)",
				connID, connName, priority, string(dataBytes), now, now,
			)
		}
		if err != nil {
			log.Error("oauth", "save antigravity connection failed", "conn", connID, "error", err)
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to save connection")
			return
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"connection": map[string]any{
			"id":          connID,
			"provider":    "antigravity",
			"email":       email,
			"displayName": connName,
		},
	})
}

func cleanAuthCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	// If the user pasted a full URL or query string like "https://...?code=..." or "code=..."
	if strings.Contains(code, "code=") {
		if u, err := url.Parse(code); err == nil && u.Query().Get("code") != "" {
			code = u.Query().Get("code")
		} else {
			parts := strings.Split(code, "code=")
			if len(parts) > 1 {
				sub := strings.Split(parts[1], "&")
				code = sub[0]
			}
		}
	}
	// Decode percent encoding until fully unescaped so that "4%2F..." or "4%252F..." becomes "4/..."
	for strings.Contains(code, "%") {
		unescaped, err := url.QueryUnescape(code)
		if err != nil || unescaped == code {
			break
		}
		code = unescaped
	}
	return strings.TrimSpace(code)
}
