// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
)

// OAuthHandler handles OAuth token import and social auth exchange endpoints.
type OAuthHandler struct {
	Repo *db.Repo
}

// NewOAuthHandler initializes an OAuthHandler.
func NewOAuthHandler(repo *db.Repo) *OAuthHandler {
	return &OAuthHandler{Repo: repo}
}

// readOptionalJSONBody decodes a request body into v when one is present. It
// returns false after writing a 400 when the body is malformed, so callers
// never misreport a decode failure as a missing field.
func readOptionalJSONBody(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return false
	}
	if len(raw) == 0 {
		return true
	}
	if err := json.Unmarshal(raw, v); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// HandleOAuthImport saves credentials from CLI token import (Codex, Cursor, GitLab, etc.).
// POST /api/oauth/{provider}/import
func (h *OAuthHandler) HandleOAuthImport(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if provider == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken,omitempty"`
		APIKey       string `json:"apiKey,omitempty"`
		MachineID    string `json:"machineId,omitempty"`
		Name         string `json:"name,omitempty"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	credential := req.AccessToken
	if credential == "" {
		credential = req.APIKey
	}
	if credential == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing accessToken or apiKey")
		return
	}

	connName := req.Name
	if connName == "" {
		connName = provider + " import"
	}

	connSuffix := randomStringOr500(w, 12)
	if connSuffix == "" {
		return
	}
	connID := provider + "-import-" + connSuffix

	// Build data JSON with provider-specific fields
	dataFields := map[string]any{
		"apiKey": credential,
	}
	if req.RefreshToken != "" {
		dataFields["refreshToken"] = req.RefreshToken
	}
	if req.MachineID != "" {
		dataFields["providerSpecificData"] = map[string]any{
			"machineId": req.MachineID,
		}
	}

	data, err := json.Marshal(dataFields)
	if err != nil {
		log.Error("oauth", "marshal import data failed", "provider", provider, "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to process connection data")
		return
	}

	now := currentTimestamp()
	_, err = h.Repo.RawDB().ExecContext(r.Context(),
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, ?, 'apikey', ?, 1, ?, ?, ?)`,
		connID, provider, connName, string(data), now, now,
	)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("save connection: %v", err))
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"id":         connID,
		"provider":   provider,
		"name":       connName,
		"connection": connID,
	})
}

// HandleOAuthKiroSocialAuthorize generates Kiro social auth URL with PKCE.
// GET /api/oauth/kiro/social-authorize?provider=google|github
// Upstream parity (KiroService.buildSocialLoginUrl): the desktop auth service
// (prod.us-east-1.auth.desktop.kiro.dev/login), NOT the Cognito hosted UI —
// Cognito only whitelists the kiro:// protocol and rejects localhost.
func (h *OAuthHandler) HandleOAuthKiroSocialAuthorize(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("provider")
	if p != "google" && p != "github" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid provider, use 'google' or 'github'")
		return
	}

	// Generate PKCE challenge
	codeVerifier, err := pkceCodeVerifier()
	if err != nil {
		log.Error("oauth", "kiro social PKCE verifier generation failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate PKCE verifier")
		return
	}
	codeChallenge := sha256Base64(codeVerifier)
	state := randomStringOr500(w, 32)
	if state == "" {
		return
	}

	idp := "Google"
	if p == "github" {
		idp = "Github"
	}
	redirectURI := "kiro://kiro.kiroAgent/authenticate-success"
	authURL := fmt.Sprintf(
		"https://prod.us-east-1.auth.desktop.kiro.dev/login?idp=%s&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256&state=%s&prompt=select_account",
		idp, url.QueryEscape(redirectURI), codeChallenge, state,
	)

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"authUrl":       authURL,
		"state":         state,
		"codeVerifier":  codeVerifier,
		"codeChallenge": codeChallenge,
		"provider":      p,
	})
}

// kiroSocialHTTPClient bounds the social token exchange like the sibling
// Kiro import clients; http.DefaultClient has no timeout, so a stalled
// upstream would hang the handler until the browser disconnects.
var kiroSocialHTTPClient = &http.Client{Timeout: 15 * time.Second}

// kiroSocialExchangeURL is a var so handler tests can point the exchange at a
// local upstream.
var kiroSocialExchangeURL = "https://prod.us-east-1.auth.desktop.kiro.dev/oauth/token"

// HandleOAuthKiroSocialExchange exchanges auth code for Kiro tokens.
// POST /api/oauth/kiro/social-exchange
// Upstream parity (KiroService.exchangeSocialCode): the desktop auth service
// /oauth/token (JSON contract), not the Cognito form endpoint. The redirect
// URI must match the authorize step or the exchange is rejected.
func (h *OAuthHandler) HandleOAuthKiroSocialExchange(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"codeVerifier"`
		Provider     string `json:"provider"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Code == "" || req.CodeVerifier == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing code or codeVerifier")
		return
	}
	if req.Provider != "" && req.Provider != "google" && req.Provider != "github" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid provider, use 'google' or 'github'")
		return
	}

	exchangePayload, err := json.Marshal(map[string]string{
		"code":          req.Code,
		"code_verifier": req.CodeVerifier,
		"redirect_uri":  "kiro://kiro.kiroAgent/authenticate-success",
	})
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to encode exchange request")
		return
	}
	tokenReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		kiroSocialExchangeURL,
		bytes.NewReader(exchangePayload))
	if err != nil {
		log.Error("oauth", "kiro social token exchange request failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "token exchange failed")
		return
	}
	tokenReq.Header.Set("Content-Type", "application/json")
	tokenResp, err := kiroSocialHTTPClient.Do(tokenReq)
	if err != nil {
		log.Error("oauth", "kiro social token exchange request failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "token exchange failed")
		return
	}
	defer func() { _ = tokenResp.Body.Close() }()

	var tokenData struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpiresIn    int    `json:"expiresIn"`
		ProfileArn   string `json:"profileArn"`
	}
	rawBody, err := io.ReadAll(io.LimitReader(tokenResp.Body, 1<<20))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to read token response")
		return
	}
	if tokenResp.StatusCode != http.StatusOK {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, fmt.Sprintf("token exchange returned %d: %s", tokenResp.StatusCode, truncateForError(rawBody)))
		return
	}
	if err := json.Unmarshal(rawBody, &tokenData); err != nil || tokenData.AccessToken == "" {
		log.Error("oauth", "decode kiro social token response failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to decode token response")
		return
	}

	// Save as kiro provider connection (upstream social-exchange parity).
	connSuffix := randomStringOr500(w, 12)
	if connSuffix == "" {
		return
	}
	connID := "kiro-oauth-" + connSuffix
	expiresIn := tokenData.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	dataMap := map[string]any{
		"accessToken":  tokenData.AccessToken,
		"refreshToken": tokenData.RefreshToken,
		"expiresAt":    time.Now().Add(time.Duration(expiresIn) * time.Second).UTC().Format(time.RFC3339),
		"providerSpecificData": map[string]any{
			"profileArn": tokenData.ProfileArn,
			"authMethod": req.Provider,
			"provider":   titleProvider(req.Provider),
		},
	}
	data, err := json.Marshal(dataMap)
	if err != nil {
		log.Error("oauth", "marshal Kiro social data failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to process connection data")
		return
	}
	if h.Repo != nil && h.Repo.RawDB() != nil {
		if err := h.Repo.UpsertProviderConnectionFull(connID, "kiro", "oauth", "Kiro Social", nil, string(data)); err != nil {
			log.Error("oauth", "save Kiro social connection failed", "error", err)
			// The token is one-shot and the row was not written: answering
			// success would burn it with nothing stored, so let the client retry.
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("failed to save connection: %v", err))
			return
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"connection": map[string]any{
			"id":       connID,
			"provider": "kiro",
		},
	})
}

// HandleOAuthCodexBulkImport handles bulk Codex token import.
// POST /api/oauth/codex/bulk-import
func (h *OAuthHandler) HandleOAuthCodexBulkImport(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req struct {
		Tokens []struct {
			AccessToken string `json:"accessToken"`
			Name        string `json:"name,omitempty"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	var imported []string
	for _, t := range req.Tokens {
		if t.AccessToken == "" {
			continue
		}
		name := t.Name
		if name == "" {
			name = "Codex import"
		}
		connSuffix := randomStringOr500(w, 12)
		if connSuffix == "" {
			return
		}
		connID := "codex-bulk-" + connSuffix
		data, err := json.Marshal(map[string]string{"accessToken": t.AccessToken})
		if err != nil {
			log.Error("oauth", "marshal Codex bulk import failed", "error", err)
			continue
		}
		now := currentTimestamp()
		_, err = h.Repo.RawDB().ExecContext(r.Context(),
			`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, 'codex', 'oauth', ?, 1, ?, ?, ?)`,
			connID, name, string(data), now, now,
		)
		if err == nil {
			imported = append(imported, connID)
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"imported": imported,
		"count":    len(imported),
	})
}

func titleProvider(p string) string {
	if p == "google" {
		return "Google"
	}
	if p == "github" {
		return "GitHub"
	}
	return p
}

// truncateForError caps upstream bodies in error messages so token endpoints
// that echo the request cannot leak credentials into logs or API responses.
func truncateForError(b []byte) string {
	if len(b) > 200 {
		return string(b[:200])
	}
	return string(b)
}

func currentTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// randRead is crypto/rand.Read behind a variable so tests can force the
// failure path. Production code never replaces it.
var randRead = rand.Read

// randomString returns n characters drawn uniformly from [a-zA-Z0-9] using
// crypto/rand. Bytes above the largest multiple of the alphabet size are
// rejected and resampled, so no character is more likely than another.
//
// It fails closed: a crypto/rand error is returned, never papered over with a
// predictable math/rand value. These strings are OAuth state, nonces, PKCE
// verifiers and connection ids, so a guessable value would let an attacker
// forge or redeem a flow.
func randomString(n int) (string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	const limit = 256 - 256%len(letters) // drop the biased tail of the byte range
	out := make([]byte, 0, n)
	buf := make([]byte, n)
	for len(out) < n {
		if _, err := randRead(buf); err != nil {
			return "", fmt.Errorf("generate random string: %w", err)
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out = append(out, letters[int(b)%len(letters)])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}

// randomStringOr500 returns n random characters, or writes a 500 and returns
// "". Callers treat "" as failure: randomString never returns it for n > 0.
func randomStringOr500(w http.ResponseWriter, n int) string {
	s, err := randomString(n)
	if err != nil {
		log.Error("oauth", "random string generation failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate secure random value")
		return ""
	}
	return s
}

// queryOrRandomState returns ?state= when the caller supplied one, else a fresh
// 32-character state. It writes a 500 and returns "" when crypto/rand fails.
func queryOrRandomState(w http.ResponseWriter, r *http.Request) string {
	if s := r.URL.Query().Get("state"); s != "" {
		return s
	}
	return randomStringOr500(w, 32)
}

// pkceCodeVerifier returns an RFC 7636 code verifier: 43 unreserved characters
// (base64url of 32 random bytes, no padding), inside the 43–128 range with 256
// bits of entropy. crypto/rand only, no math/rand fallback: a predictable
// verifier lets an observer redeem the authorization code.
func pkceCodeVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate PKCE code verifier: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Base64(input string) string {
	h := sha256.Sum256([]byte(input))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
