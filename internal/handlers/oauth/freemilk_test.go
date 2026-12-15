package oauth

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/dbtest"
	"9routerx/proxy/internal/providers/freemilk"
)

func TestFreeMilkDisabled(t *testing.T) {
	freemilk.SetEnabled(false)
	h := NewOAuthHandler(nil)
	for _, tt := range []struct {
		name, method string
		handler      http.HandlerFunc
	}{
		{"authorize", "GET", h.HandleFreeMilkAuthorize}, {"exchange", "POST", h.HandleFreeMilkExchange},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tt.handler(w, httptest.NewRequest(tt.method, "/api/oauth/freemilk/"+tt.name, nil))
			if w.Code != 403 || !strings.Contains(w.Body.String(), "FREEMILK_ENABLED") {
				t.Errorf("gate returned %d", w.Code)
			}
		})
	}
}

const testRedirect = "org.example.router:/callback"

func TestFreeMilkAuthorizeUsesClientConstants(t *testing.T) {
	freemilk.SetEnabled(true)
	t.Cleanup(func() { freemilk.SetEnabled(false) })
	w := httptest.NewRecorder()
	NewOAuthHandler(nil).HandleFreeMilkAuthorize(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("authorize status %d", w.Code)
	}
	var got struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatal("invalid authorize response")
	}
	u, err := url.Parse(got.URL)
	if err != nil || u.Query().Get("client_id") != freemilk.GoogleClientID || u.Query().Get("redirect_uri") != freemilk.GoogleRedirectURI {
		t.Fatal("authorize must use the FreeMilk client constants")
	}
}

func TestFreeMilkCallback(t *testing.T) {
	for _, tt := range []struct{ name, suffix, want string }{
		{"query", "?code=A%2BB&state=s", "A+B"}, {"fragment", "#state=s&code=a%26b", "a&b"},
		{"split", "?state=s#code=q", "q"}, {"wrong state", "?code=q&state=wrong", ""},
		{"error", "?code=q&state=s#error=denied", ""}, {"empty error", "?error=&state=s&code=q", ""},
		{"missing code", "#state=s", ""}, {"missing state", "?code=a", ""},
		{"conflict", "?state=s&code=a#state=b", ""}, {"wrong redirect", "/other?code=q&state=s", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, err := parseFreeMilkCallback(testRedirect+tt.suffix, testRedirect, "s")
			if (err != nil) != (tt.want == "") || code != tt.want {
				t.Error("callback validation failed")
			}
		})
	}
}

func TestFreeMilkAuthorizeExchange(t *testing.T) {
	freemilk.SetEnabled(true)
	t.Cleanup(func() { freemilk.SetEnabled(false) })
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	if err := dbtest.CreateTables(sqlDB); err != nil {
		t.Fatal(err)
	}
	h := NewOAuthHandler(db.NewRepo(sqlDB))
	var auth struct {
		URL      string `json:"url"`
		State    string `json:"state"`
		Verifier string `json:"codeVerifier"`
		Device   string `json:"deviceId"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if r.Method != "POST" || r.FormValue("grant_type") != "authorization_code" || r.FormValue("client_id") != "test-client" || r.FormValue("code") != "test-code" || r.FormValue("code_verifier") != auth.Verifier || r.FormValue("redirect_uri") != testRedirect {
				t.Error("wrong PKCE exchange")
			}
			io.WriteString(w, `{"id_token":"local-identity"}`)
		case "/auth/google":
			var body struct {
				Identity string `json:"identity_token"`
			}
			if r.Method != "POST" || r.Header.Get("X-Device-Id") != auth.Device || json.UnmarshalRead(r.Body, &body) != nil || body.Identity != "local-identity" {
				t.Error("wrong login request")
			}
			io.WriteString(w, `{"access_token":"local-access","refresh_token":"local-refresh","expires_in":3600}`)
		case "/auth/me":
			if r.Header.Get("Authorization") != "Bearer local-access" || r.Header.Get("X-Device-Id") != auth.Device {
				t.Error("wrong profile request")
			}
			io.WriteString(w, `{"name":"Example","email":"example@example.org"}`)
		default:
			t.Error("unexpected URL")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	login := freeMilkLogin{client: freemilk.Client{HTTP: srv.Client(), BaseURL: srv.URL}, clientID: "test-client", redirect: testRedirect, tokenURL: srv.URL + "/token"}
	w := httptest.NewRecorder()
	login.authorize(w)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &auth) != nil || auth.State == "" || auth.Device == "" || len(auth.Verifier) != 43 {
		t.Fatal("invalid authorize response")
	}
	u, err := url.Parse(auth.URL)
	if err != nil || u.Host != "accounts.google.com" {
		t.Fatal("invalid authorization URL")
	}
	hash := sha256.Sum256([]byte(auth.Verifier))
	for k, v := range map[string]string{"client_id": "test-client", "redirect_uri": testRedirect, "response_type": "code", "scope": "openid email profile", "code_challenge_method": "S256", "state": auth.State, "code_challenge": base64.RawURLEncoding.EncodeToString(hash[:]), "prompt": "select_account", "access_type": "offline"} {
		if u.Query().Get(k) != v {
			t.Errorf("wrong %s", k)
		}
	}
	payload, err := json.Marshal(map[string]string{"callbackUrl": testRedirect + "#code=test-code&state=" + auth.State, "state": auth.State, "codeVerifier": auth.Verifier, "deviceId": auth.Device, "name": "Test"})
	if err != nil {
		t.Fatal(err)
	}
	send := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		login.exchange(h, rec, httptest.NewRequest("POST", "/api/oauth/freemilk/exchange", bytes.NewReader(payload)))
		return rec
	}
	rec := send()
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "local-") {
		t.Fatalf("unsafe or failed exchange, status %d", rec.Code)
	}
	if send().Code != 400 {
		t.Error("callback replay accepted")
	}
	conn, err := h.Repo.GetProviderConnectionByID("freemilk-" + shortHash("local-refresh"))
	if err != nil || conn == nil || conn.Provider != "freemilk" || conn.Name == nil || *conn.Name != "example@example.org" || conn.AuthType != "oauth" {
		t.Fatal("missing account")
	}
	var data struct {
		APIKey   string `json:"apiKey"`
		Access   string `json:"accessToken"`
		Refresh  string `json:"refreshToken"`
		Expires  string `json:"expiresAt"`
		Email    string `json:"email"`
		Specific struct {
			Device string `json:"deviceId"`
			Method string `json:"authMethod"`
		} `json:"providerSpecificData"`
	}
	if json.Unmarshal([]byte(conn.Data), &data) != nil || data.APIKey != "local-access" || data.Access != data.APIKey || data.Refresh != "local-refresh" || data.Expires == "" || data.Email != *conn.Name || data.Specific.Device != auth.Device || data.Specific.Method != "oauth" {
		t.Error("stored session mismatch")
	}
}
