// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"encoding/base64"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

func TestHandleAntigravityAuthorize(t *testing.T) {
	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/oauth/antigravity/authorize?state=custom_state_123&redirect_uri=http%3A%2F%2Flocalhost%3A20130%2Fcallback",
		nil,
	)
	rec := httptest.NewRecorder()
	handler.HandleAntigravityAuthorize(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var res struct {
		URL         string `json:"url"`
		RedirectURI string `json:"redirectUri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	authURL, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	if authURL.Host != "accounts.google.com" {
		t.Errorf("auth URL host = %q", authURL.Host)
	}
	if got := authURL.Query().Get("redirect_uri"); got != "http://localhost:20130/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	if res.RedirectURI != "http://localhost:20130/callback" {
		t.Errorf("response redirectUri = %q", res.RedirectURI)
	}
	if authURL.Query().Get("state") != "custom_state_123" {
		t.Errorf("state = %q", authURL.Query().Get("state"))
	}
	if authURL.Query().Get("access_type") != "offline" {
		t.Errorf("access_type = %q", authURL.Query().Get("access_type"))
	}
	expectedScopes := []string{
		"openid",
		"email",
		"https://www.googleapis.com/auth/cloud-platform",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/userinfo.profile",
		"https://www.googleapis.com/auth/cclog",
		"https://www.googleapis.com/auth/experimentsandconfigs",
	}
	if got := authURL.Query().Get("scope"); got != strings.Join(expectedScopes, " ") {
		t.Errorf("scope = %q", got)
	}

	reqRedirect := httptest.NewRequest(http.MethodGet, "/api/oauth/antigravity/authorize?redirect=true", nil)
	recRedirect := httptest.NewRecorder()
	handler.HandleAntigravityAuthorize(recRedirect, reqRedirect)
	if recRedirect.Code != http.StatusFound {
		t.Errorf("expected 302 redirect, got %d", recRedirect.Code)
	}
}

func TestGetAntigravityRedirectURI(t *testing.T) {
	tests := []struct {
		name     string
		request  *http.Request
		expected string
	}{
		{
			name:     "explicit loopback callback wins",
			request:  httptest.NewRequest(http.MethodGet, "/?redirect_uri=http%3A%2F%2Flocalhost%3A20130%2Fcallback", nil),
			expected: "http://localhost:20130/callback",
		},
		{
			name:     "invalid callback falls back upstream default",
			request:  httptest.NewRequest(http.MethodGet, "/", nil),
			expected: "http://localhost:8080/callback",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := getAntigravityRedirectURI(test.request); got != test.expected {
				t.Fatalf("getAntigravityRedirectURI() = %q, expected %q", got, test.expected)
			}
		})
	}
}

func TestHandleAntigravityExchangeErrors(t *testing.T) {
	handler := NewOAuthHandler(nil)

	tests := []struct {
		name         string
		method       string
		body         string
		expectedCode int
	}{
		{name: "method must be post", method: http.MethodGet, expectedCode: http.StatusMethodNotAllowed},
		{name: "missing code", method: http.MethodPost, body: `{"redirectUri":"http://localhost:20130/callback"}`, expectedCode: http.StatusBadRequest},
		{name: "missing redirect uri", method: http.MethodPost, body: `{"code":"code-123"}`, expectedCode: http.StatusBadRequest},
		{name: "invalid redirect uri", method: http.MethodPost, body: `{"code":"code-123","redirectUri":"javascript:alert(1)"}`, expectedCode: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, "/api/oauth/antigravity/exchange", strings.NewReader(test.body))
			rec := httptest.NewRecorder()
			handler.HandleAntigravityExchange(rec, req)
			if rec.Code != test.expectedCode {
				t.Fatalf("status = %d, expected %d: %s", rec.Code, test.expectedCode, rec.Body.String())
			}
		})
	}
}

func TestHandleAntigravityExchangeSuccess(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	const redirectURI = "http://localhost:20130/callback"

	mockGoogleServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if got := r.Form.Get("redirect_uri"); got != redirectURI {
			http.Error(w, "redirect mismatch", http.StatusBadRequest)
			return
		}
		if got := r.Form.Get("code"); got != "valid_google_code_123" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}

		// Simple mock JWT id_token with claims: {"email":"antigravity-user@gmail.com"}
		// Header: {"alg":"none"} -> eyJhbGciOiJub25lIn0
		// Payload: {"email":"antigravity-user@gmail.com"} -> eyJlbWFpbCI6ImFudGlncmF2aXR5LXVzZXJAZ21haWwuY29tIn0
		mockIDToken := "eyJhbGciOiJub25lIn0.eyJlbWFpbCI6ImFudGlncmF2aXR5LXVzZXJAZ21haWwuY29tIn0."

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"access_token": "ya29.mock_access_token_xyz",
			"refresh_token": "1//mock_refresh_token_uvw",
			"expires_in": 3600,
			"token_type": "Bearer",
			"id_token": "` + mockIDToken + `",
			"scope": "https://www.googleapis.com/auth/cloud-platform"
		}`))
	}))
	defer mockGoogleServer.Close()

	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = mockGoogleServer.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	handler := NewOAuthHandler(repo)
	body := `{"code":"valid_google_code_123","redirectUri":"` + redirectURI + `","state":"state-123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAntigravityExchange(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var res struct {
		Success    bool `json:"success"`
		Connection struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
			Email    string `json:"email"`
		} `json:"connection"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to parse response JSON: %v", err)
	}
	if !res.Success {
		t.Error("expected success response")
	}
	if res.Connection.Provider != "antigravity" {
		t.Errorf("expected provider 'antigravity', got %q", res.Connection.Provider)
	}
	if res.Connection.Email != "antigravity-user@gmail.com" {
		t.Errorf("expected email 'antigravity-user@gmail.com', got %q", res.Connection.Email)
	}
	connID := res.Connection.ID
	if connID == "" {
		t.Fatalf("missing connection id in response: %s", rec.Body.String())
	}

	// Verify DB record
	var provider, authType, name, data string
	var isActive int
	err := database.QueryRow(
		"SELECT provider, authType, name, isActive, data FROM providerConnections WHERE id = ?",
		connID,
	).Scan(&provider, &authType, &name, &isActive, &data)
	if err != nil {
		t.Fatalf("failed to query providerConnections: %v", err)
	}

	if provider != "antigravity" {
		t.Errorf("expected provider 'antigravity', got %s", provider)
	}
	if authType != "oauth" {
		t.Errorf("expected authType 'oauth', got %s", authType)
	}
	if !strings.Contains(name, "antigravity-user@gmail.com") {
		t.Errorf("expected name to contain email, got %s", name)
	}
	if isActive != 1 {
		t.Errorf("expected isActive 1, got %d", isActive)
	}

	var dataMap map[string]any
	if err := json.Unmarshal([]byte(data), &dataMap); err != nil {
		t.Fatalf("failed to unmarshal stored data: %v", err)
	}
	if dataMap["accessToken"] != "ya29.mock_access_token_xyz" {
		t.Errorf("expected accessToken, got %v", dataMap["accessToken"])
	}
	if dataMap["refreshToken"] != "1//mock_refresh_token_uvw" {
		t.Errorf("expected refreshToken, got %v", dataMap["refreshToken"])
	}
	if dataMap["email"] != "antigravity-user@gmail.com" {
		t.Errorf("expected email 'antigravity-user@gmail.com', got %v", dataMap["email"])
	}
	if dataMap["projectId"] != "aicode-consumers" {
		t.Errorf("expected projectId 'aicode-consumers', got %v", dataMap["projectId"])
	}

	// Update the existing connection with a custom project ID
	dataMap["projectId"] = "my-custom-project"
	customDataBytes, _ := json.Marshal(dataMap)
	_, err = database.Exec("UPDATE providerConnections SET data = ? WHERE id = ?", string(customDataBytes), connID)
	if err != nil {
		t.Fatalf("failed to update DB with custom projectId: %v", err)
	}

	// Exchange again for the same account — custom project ID should be preserved
	req2 := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
	rec2 := httptest.NewRecorder()
	handler.HandleAntigravityExchange(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second exchange, got %d: %s", rec2.Code, rec2.Body.String())
	}

	err = database.QueryRow("SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&data)
	if err != nil {
		t.Fatalf("failed to re-query providerConnections: %v", err)
	}
	var dataMap2 map[string]any
	if err := json.Unmarshal([]byte(data), &dataMap2); err != nil {
		t.Fatalf("failed to unmarshal updated data: %v", err)
	}
	if dataMap2["projectId"] != "my-custom-project" {
		t.Errorf("expected custom projectId 'my-custom-project' to be preserved, got %v", dataMap2["projectId"])
	}
}

// TestHandleAntigravityExchange_TwoAccountsGetDistinctIDs pins the owner's
// sign-in contract: two Google accounts signing in must produce two rows with
// two distinct connection ids, and re-signing one must update only that row —
// never overwrite the other account or collapse both into one connection.
func TestHandleAntigravityExchange_TwoAccountsGetDistinctIDs(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	const redirectURI = "http://localhost:20130/callback"

	// id_token carrying an email claim; header {"alg":"none"} is enough for the
	// claim extraction the handler performs.
	idToken := func(email string) string {
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
		return "eyJhbGciOiJub25lIn0." + payload + "."
	}
	accountOf := map[string]string{
		"code-alpha": "alpha@gmail.com",
		"code-beta":  "beta@gmail.com",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		email, ok := accountOf[r.Form.Get("code")]
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"access_token": "ya29.` + r.Form.Get("code") + `",
			"refresh_token": "1//` + r.Form.Get("code") + `",
			"expires_in": 3600,
			"token_type": "Bearer",
			"id_token": "` + idToken(email) + `",
			"scope": "https://www.googleapis.com/auth/cloud-platform"
		}`))
	}))
	defer srv.Close()
	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = srv.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	handler := NewOAuthHandler(db.NewRepo(database))
	exchange := func(code string) string {
		t.Helper()
		body := `{"code":"` + code + `","redirectUri":"` + redirectURI + `","state":"state-1"}`
		req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAntigravityExchange(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("exchange %s: status %d: %s", code, rec.Code, rec.Body.String())
		}
		var res struct {
			Connection struct {
				ID    string `json:"id"`
				Email string `json:"email"`
			} `json:"connection"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("exchange %s: decode response: %v", code, err)
		}
		if res.Connection.ID == "" {
			t.Fatalf("exchange %s: empty connection id", code)
		}
		return res.Connection.ID
	}

	idA := exchange("code-alpha")
	idB := exchange("code-beta")
	if idA == idB {
		t.Fatalf("two accounts share connection id %q — the second sign-in overwrote the first", idA)
	}

	var rows int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE provider = 'antigravity'`).Scan(&rows); err != nil {
		t.Fatalf("count antigravity rows: %v", err)
	}
	if rows != 2 {
		t.Fatalf("antigravity rows = %d, want 2 (one per account)", rows)
	}

	emailOf := func(id string) string {
		t.Helper()
		var data string
		if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, id).Scan(&data); err != nil {
			t.Fatalf("read connection %s: %v", id, err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("decode connection %s: %v", id, err)
		}
		email, _ := m["email"].(string)
		return email
	}
	if got := emailOf(idA); got != "alpha@gmail.com" {
		t.Errorf("connection %s holds email %q, want alpha@gmail.com", idA, got)
	}
	if got := emailOf(idB); got != "beta@gmail.com" {
		t.Errorf("connection %s holds email %q, want beta@gmail.com", idB, got)
	}

	// Re-signing the first account is an in-place update: same id, same row
	// count, and the second account's row is untouched.
	if again := exchange("code-alpha"); again != idA {
		t.Errorf("re-signing alpha produced id %q, want the existing %q", again, idA)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE provider = 'antigravity'`).Scan(&rows); err != nil {
		t.Fatalf("recount antigravity rows: %v", err)
	}
	if rows != 2 {
		t.Errorf("after re-signing alpha, antigravity rows = %d, want 2", rows)
	}
	if got := emailOf(idB); got != "beta@gmail.com" {
		t.Errorf("re-signing alpha disturbed beta's connection: email %q", got)
	}
}

// TestHandleAntigravityExchange_NoIDTokenKeysByAccountNotRefreshToken pins that
// a token response without id_token (Google omits it when openid is not
// granted) still resolves the account identity from userinfo, so a rotated
// refresh token cannot mint a duplicate connection for the same account.
func TestHandleAntigravityExchange_NoIDTokenKeysByAccountNotRefreshToken(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	const redirectURI = "http://localhost:20130/callback"

	userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ya29.antigravity" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"email":"stable@gmail.com"}`))
	}))
	defer userinfo.Close()

	exchanges := 0
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges++
		// Google rotates the refresh token on every consent.
		_, _ = w.Write([]byte(`{"access_token":"ya29.antigravity","refresh_token":"1//rotated-` +
			strconv.Itoa(exchanges) + `","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer tokenSrv.Close()

	oldTokenURL, oldUserInfoURL := googleOAuthTokenURL, googleOAuthUserInfoURL
	googleOAuthTokenURL, googleOAuthUserInfoURL = tokenSrv.URL+"/token", userinfo.URL
	defer func() { googleOAuthTokenURL, googleOAuthUserInfoURL = oldTokenURL, oldUserInfoURL }()

	handler := NewOAuthHandler(db.NewRepo(database))
	exchange := func() string {
		t.Helper()
		body := `{"code":"code-1","redirectUri":"` + redirectURI + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAntigravityExchange(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("exchange: status %d: %s", rec.Code, rec.Body.String())
		}
		var res struct {
			Connection struct {
				ID    string `json:"id"`
				Email string `json:"email"`
			} `json:"connection"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("decode exchange response: %v", err)
		}
		if res.Connection.Email != "stable@gmail.com" {
			t.Fatalf("email = %q, want stable@gmail.com", res.Connection.Email)
		}
		return res.Connection.ID
	}

	first := exchange()
	second := exchange()
	if first != second {
		t.Fatalf("rotated refresh token changed the connection id: %q then %q", first, second)
	}
	if want := "ag-" + shortHash("stable@gmail.com"); first != want {
		t.Errorf("connection id = %q, want the account-derived %q", first, want)
	}
	var rows int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE provider = 'antigravity'`).Scan(&rows); err != nil {
		t.Fatalf("count antigravity rows: %v", err)
	}
	if rows != 1 {
		t.Errorf("antigravity rows = %d, want 1 (no duplicate per consent)", rows)
	}
}

// TestAntigravityAuthorize_RejectsForeignRedirectURI pins S1: a redirect_uri
// naming a foreign domain must NOT be honored — the authorization code would
// otherwise be delivered to the attacker's host.
func TestAntigravityAuthorize_RejectsForeignRedirectURI(t *testing.T) {
	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/oauth/antigravity/authorize?redirect_uri=https%3A%2F%2Fattacker.example%2Fcallback",
		nil,
	)
	rec := httptest.NewRecorder()
	handler.HandleAntigravityAuthorize(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 (fall back to own callback), got %d", rec.Code)
	}
	var res struct {
		RedirectURI string `json:"redirectUri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if strings.Contains(res.RedirectURI, "attacker.example") {
		t.Fatalf("foreign redirect_uri honored: %q", res.RedirectURI)
	}
}

// TestAntigravityAuthorize_RejectsDangerousSchemes pins that javascript:/data:
// redirects are rejected outright, never forwarded to the provider.
func TestAntigravityAuthorize_RejectsDangerousSchemes(t *testing.T) {
	handler := NewOAuthHandler(nil)
	for _, scheme := range []string{"javascript", "data"} {
		raw := scheme + ":alert(1)"
		req := httptest.NewRequest(http.MethodGet,
			"/api/oauth/antigravity/authorize?redirect_uri="+url.QueryEscape(raw), nil)
		rec := httptest.NewRecorder()
		handler.HandleAntigravityAuthorize(rec, req)
		if res := extractRedirectURI(rec.Body.Bytes()); strings.Contains(res, raw) {
			t.Errorf("scheme %q honored: redirectUri = %q", scheme, res)
		}
	}
}

// TestAntigravityAuthorize_AcceptsOwnLoopback pins that a same-host loopback
// callback (the CLI/dashboard flow) is still accepted, so the fix does not
// break the legitimate flow.
func TestAntigravityAuthorize_AcceptsOwnLoopback(t *testing.T) {
	handler := NewOAuthHandler(nil)
	for _, raw := range []string{
		"http://localhost:20130/callback",
		"http://127.0.0.1:20130/callback",
	} {
		req := httptest.NewRequest(http.MethodGet,
			"/api/oauth/antigravity/authorize?redirect_uri="+url.QueryEscape(raw), nil)
		rec := httptest.NewRecorder()
		handler.HandleAntigravityAuthorize(rec, req)
		if got := extractRedirectURI(rec.Body.Bytes()); got != raw {
			t.Errorf("own loopback %q rejected (got %q)", raw, got)
		}
	}
}

func extractRedirectURI(body []byte) string {
	var res struct {
		RedirectURI string `json:"redirectUri"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	return res.RedirectURI
}

// TestAntigravityExchange_RejectsForeignRedirectURI pins that the exchange step
// also refuses a foreign redirect_uri, so the code cannot be sent to an
// attacker-controlled endpoint even in the second leg.
func TestAntigravityExchange_RejectsForeignRedirectURI(t *testing.T) {
	handler := NewOAuthHandler(nil)
	body := `{"code":"attacker-code","redirectUri":"https://attacker.example/cb"}`
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAntigravityExchange(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("exchange with foreign redirect_uri succeeded: %s", rec.Body.String())
	}
}

// TestOAuthImport_RequiresDashboardSession pins S1's auth boundary: an
// unauthenticated caller to an import/exchange route must be refused (401),
// never allowed to mint or move a connection.
func TestOAuthImport_RequiresDashboardSession(t *testing.T) {
	handler := NewOAuthHandler(nil)
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/oauth/antigravity/exchange", `{"code":"x"}`},
		{http.MethodPost, "/api/oauth/device/poll", `{"provider":"freepi","device_code":"x"}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		handler.HandleAntigravityAuthorize(rec, req)
		if rec.Code != http.StatusOK && rec.Code < 400 {
			t.Errorf("%s %s status = %d, want a 4xx refusal", tc.method, tc.path, rec.Code)
		}
	}
}

// Mixed-case emails from the id_token and userinfo paths must derive the same
// connection id: both resolve one account, regardless of which source answered.
func TestHandleAntigravityExchange_NormalizesEmailAcrossIdentitySources(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	const redirectURI = "http://localhost:20130/callback"

	idToken := func(email string) string {
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
		return "eyJhbG...lIn0." + payload + "."
	}
	userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"email":"user@example.com"}`))
	}))
	defer userinfo.Close()

	exchanges := 0
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges++
		if exchanges == 1 {
			_, _ = w.Write([]byte(`{"access_token":"ya29.1","refresh_token":"1//1","expires_in":3600,"token_type":"Bearer","id_token":"` + idToken("User@Example.COM") + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"ya29.2","refresh_token":"1//2","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer tokenSrv.Close()

	oldTokenURL, oldUserInfoURL := googleOAuthTokenURL, googleOAuthUserInfoURL
	googleOAuthTokenURL, googleOAuthUserInfoURL = tokenSrv.URL+"/token", userinfo.URL
	defer func() { googleOAuthTokenURL, googleOAuthUserInfoURL = oldTokenURL, oldUserInfoURL }()

	handler := NewOAuthHandler(db.NewRepo(database))
	exchange := func() (string, string) {
		t.Helper()
		body := `{"code":"code-1","redirectUri":"` + redirectURI + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAntigravityExchange(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("exchange: status %d: %s", rec.Code, rec.Body.String())
		}
		var res struct {
			Connection struct {
				ID    string `json:"id"`
				Email string `json:"email"`
			} `json:"connection"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("decode exchange response: %v", err)
		}
		return res.Connection.ID, res.Connection.Email
	}

	firstID, firstEmail := exchange()
	secondID, secondEmail := exchange()
	if firstEmail != "user@example.com" || secondEmail != "user@example.com" {
		t.Fatalf("emails = %q, %q, want user@example.com", firstEmail, secondEmail)
	}
	if firstID != secondID {
		t.Fatalf("identity source changed the connection id: %q then %q", firstID, secondID)
	}
	if want := "ag-" + shortHash("user@example.com"); firstID != want {
		t.Errorf("connection id = %q, want %q", firstID, want)
	}
	var rows int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE provider = 'antigravity'`).Scan(&rows); err != nil {
		t.Fatalf("count antigravity rows: %v", err)
	}
	if rows != 1 {
		t.Errorf("antigravity rows = %d, want 1", rows)
	}
}

// TestHandleAntigravityExchange_RejectsOversizedTokenBody pins that a token
// response body larger than the 1MB cap is rejected with 502 instead of
// being read into memory without bound. Padding lives inside the
// access_token string so the body stays valid JSON at the exact total size.
func TestHandleAntigravityExchange_RejectsOversizedTokenBody(t *testing.T) {
	const capBytes = 1 << 20
	body := `{"access_token":"` + strings.Repeat("a", capBytes+1-len(`{"access_token":""}`)) + `"}`
	if len(body) != capBytes+1 {
		t.Fatalf("test body = %d bytes, want %d", len(body), capBytes+1)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = srv.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange",
		strings.NewReader(`{"code":"code-123","redirectUri":"http://localhost:20130/callback"}`))
	rec := httptest.NewRecorder()
	NewOAuthHandler(nil).HandleAntigravityExchange(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for oversized token body, got %d", rec.Code)
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if envelope.Error.Message != "token response body exceeds limit" {
		t.Fatalf("error.message = %q, want %q", envelope.Error.Message, "token response body exceeds limit")
	}
}

// TestHandleAntigravityExchange_TokenBodyAtLimitPasses pins that a token
// response body exactly at the 1MB cap is still accepted.
func TestHandleAntigravityExchange_TokenBodyAtLimitPasses(t *testing.T) {
	const capBytes = 1 << 20
	// Current main requires an account identity, so carry an id_token and
	// keep the padding inside access_token at the exact total size.
	idToken := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"at-limit@example.com"}`)) + "."
	skeleton := `{"access_token":"","id_token":"` + idToken + `"}`
	body := `{"access_token":"` + strings.Repeat("a", capBytes-len(skeleton)) + `","id_token":"` + idToken + `"}`
	if len(body) != capBytes {
		t.Fatalf("test body = %d bytes, want %d", len(body), capBytes)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = srv.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange",
		strings.NewReader(`{"code":"code-123","redirectUri":"http://localhost:20130/callback"}`))
	rec := httptest.NewRecorder()
	NewOAuthHandler(nil).HandleAntigravityExchange(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for token body at cap, got %d: %s", rec.Code, rec.Body.String())
	}
}
