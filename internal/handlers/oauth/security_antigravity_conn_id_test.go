// 9RouterX - security tests for Antigravity OAuth connection identity.
package oauth

import (
	"database/sql"
	"encoding/base64"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// securityMockIDToken builds a base64url "alg: none" JWT carrying an email claim,
// the same shape Google returns in id_token for the exchange handler to parse.
func securityMockIDToken(email string) string {
	header := "eyJhbGciOiJub25lIn0"
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
	return header + "." + payload + "."
}

// securityGoogleTokenServer fakes Google's token endpoint: each authorization
// code maps to one account (email + access token).
func securityGoogleTokenServer(t *testing.T, accounts map[string]struct{ email, token string }) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/token") {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		acct, ok := accounts[r.Form.Get("code")]
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"` + acct.token + `","refresh_token":"rt-` + r.Form.Get("code") +
			`","expires_in":3600,"token_type":"Bearer","id_token":"` + securityMockIDToken(acct.email) + `"}`))
	}))
}

func securityExchange(t *testing.T, h *OAuthHandler, code string) (recCode int, connID, email string, respBody string) {
	t.Helper()
	body := `{"code":"` + code + `","redirectUri":"http://localhost:20130/callback"}`
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.HandleAntigravityExchange(rec, req)
	if rec.Code != http.StatusOK {
		return rec.Code, "", "", rec.Body.String()
	}
	var res struct {
		Connection struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"connection"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("parse exchange response: %v", err)
	}
	return rec.Code, res.Connection.ID, res.Connection.Email, rec.Body.String()
}

func securityReadConnection(t *testing.T, database *sql.DB, id string) (provider, data string) {
	t.Helper()
	err := database.QueryRow(`SELECT provider, data FROM providerConnections WHERE id = ?`, id).Scan(&provider, &data)
	if err != nil {
		t.Fatalf("read connection %s: %v", id, err)
	}
	return provider, data
}

// Two different Google accounts signing in must land on two distinct connection
// rows, each holding only its own token, both active, in distinct rotation
// priorities. Re-signing in with an existing email updates that account's row in
// place instead of inserting a duplicate that would double-lock the same quota.
func TestSecurityAntigravity_TwoAccountsGetDistinctConnectionIDs(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	accounts := map[string]struct{ email, token string }{
		"code-alpha": {"alpha@gmail.com", "ya29.tok-alpha"},
		"code-bravo": {"bravo@gmail.com", "ya29.tok-bravo"},
	}
	srv := securityGoogleTokenServer(t, accounts)
	defer srv.Close()
	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = srv.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	h := NewOAuthHandler(repo)
	order := []string{"code-alpha", "code-bravo"}
	ids := make(map[string]string, len(order))
	tokens := make(map[string]string, len(order))
	for _, code := range order {
		status, id, email, body := securityExchange(t, h, code)
		if status != http.StatusOK {
			t.Fatalf("exchange %s: status %d body %s", code, status, body)
		}
		if email != accounts[code].email {
			t.Fatalf("exchange %s: email %q, want %q", code, email, accounts[code].email)
		}
		if id == "" {
			t.Fatalf("exchange %s: empty connection id", code)
		}
		ids[code] = id
		tokens[code] = accounts[code].token
	}
	if ids["code-alpha"] == ids["code-bravo"] {
		t.Fatalf("two Antigravity accounts share connection id %q (one row would overwrite the other)", ids["code-alpha"])
	}

	seenPriority := map[int]bool{}
	for _, code := range order {
		var provider, data string
		var active, priority int
		err := database.QueryRow(
			`SELECT provider, data, isActive, priority FROM providerConnections WHERE id = ?`, ids[code],
		).Scan(&provider, &data, &active, &priority)
		if err != nil {
			t.Fatalf("row for %s (%s) missing: %v", code, ids[code], err)
		}
		if provider != "antigravity" || active != 1 {
			t.Errorf("%s: provider=%q isActive=%d, want antigravity/1", code, provider, active)
		}
		if !strings.Contains(data, tokens[code]) {
			t.Errorf("%s: row does not hold its own access token", code)
		}
		for other, otherTok := range tokens {
			if other != code && strings.Contains(data, otherTok) {
				t.Errorf("%s: row contains %s's access token (cross-account credential leak)", code, other)
			}
		}
		if seenPriority[priority] {
			t.Errorf("%s: priority %d already used by the other account (rotation order undefined)", code, priority)
		}
		seenPriority[priority] = true
	}

	// Same account signs in again: must refresh the existing row, not duplicate it.
	status, id2, _, body := securityExchange(t, h, "code-alpha")
	if status != http.StatusOK {
		t.Fatalf("re-exchange: status %d body %s", status, body)
	}
	if id2 != ids["code-alpha"] {
		t.Errorf("re-sign-in got id %q, want stable %q", id2, ids["code-alpha"])
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE provider = 'antigravity'`).Scan(&count); err != nil {
		t.Fatalf("count antigravity rows: %v", err)
	}
	if count != 2 {
		t.Errorf("antigravity rows = %d, want 2 (no duplicate row for the same account)", count)
	}
}

// The connection id is derived from the account email ("ag-"+sha256[:12]), so a
// row of ANOTHER provider can already own that exact id (the dashboard accepts
// an explicit connection id). The exchange must never rewrite that row's payload
// with Antigravity tokens - doing so would send the Google token to the other
// provider's upstream and silently drop that provider's credential.
func TestSecurityAntigravity_ForeignProviderRowIsNotHijacked(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	const victimEmail = "victim@gmail.com"
	squattedID := "ag-" + shortHash(victimEmail)
	const foreignData = `{"apiKey":"sk-opencode-foreign-key","defaultModel":"deepseek-v4.1-flash-free"}`
	if _, err := database.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, 'opencode', 'apikey', 'Foreign', 1, 1, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		squattedID, foreignData); err != nil {
		t.Fatalf("seed foreign row: %v", err)
	}

	srv := securityGoogleTokenServer(t, map[string]struct{ email, token string }{
		"code-victim": {victimEmail, "ya29.tok-victim"},
	})
	defer srv.Close()
	oldTokenURL := googleOAuthTokenURL
	googleOAuthTokenURL = srv.URL + "/token"
	defer func() { googleOAuthTokenURL = oldTokenURL }()

	h := NewOAuthHandler(repo)
	status, id, _, body := securityExchange(t, h, "code-victim")
	if status != http.StatusOK {
		t.Fatalf("exchange into squatted id: status %d body %s", status, body)
	}

	// 1. The foreign-provider row must be untouched: same provider, same payload,
	//    and no Antigravity token in it.
	provider, data := securityReadConnection(t, database, squattedID)
	if provider != "opencode" {
		t.Fatalf("foreign row provider changed to %q", provider)
	}
	if data != foreignData {
		t.Fatalf("foreign row payload was rewritten by an Antigravity sign-in: %s", data)
	}
	if strings.Contains(data, "ya29.tok-victim") {
		t.Fatal("Antigravity access token leaked into a foreign-provider connection row")
	}

	// 2. The Antigravity account is still connected, under its own distinct id,
	//    holding its own token.
	if id == "" || id == squattedID {
		t.Fatalf("antigravity row reused the foreign row's id %q", id)
	}
	agProvider, agData := securityReadConnection(t, database, id)
	if agProvider != "antigravity" {
		t.Errorf("new row provider = %q, want antigravity", agProvider)
	}
	if !strings.Contains(agData, "ya29.tok-victim") {
		t.Errorf("new antigravity row does not hold its own access token")
	}
}
