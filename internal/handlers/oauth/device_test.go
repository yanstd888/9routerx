// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
)

func TestFreepiDeviceFlowHandler(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	original := deviceClient.Transport
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/auth/github/device":
			if req.Method != http.MethodPost {
				t.Errorf("device method = %s, want POST", req.Method)
			}
			_, _ = rec.WriteString(`{"session_id":"fixture-session","user_code":"ABCD","verification_uri":"https://freepi.ai/activate","verification_uri_complete":"https://freepi.ai/activate?code=ABCD","interval":5,"expires_in":899}`)
		case "/auth/consent":
			_, _ = rec.WriteString(`{"ok":true}`)
		case "/auth/token":
			_, _ = rec.WriteString(`{"access_token":"fixture-access","refresh_token":"fixture-refresh","expires_in":899}`)
		default:
			t.Errorf("unexpected FreePI path %s", req.URL.Path)
			rec.WriteHeader(http.StatusNotFound)
		}
		return rec.Result(), nil
	})
	t.Cleanup(func() { deviceClient.Transport = original })

	handler := NewOAuthHandler(db.NewRepo(database))
	start := httptest.NewRecorder()
	handler.HandleDeviceStart(start, httptest.NewRequest(http.MethodPost, "/api/oauth/device/start", strings.NewReader(`{"provider":"freepi"}`)))
	if start.Code != http.StatusOK || !strings.Contains(start.Body.String(), `"verification_uri_complete":"https://freepi.ai/activate?code=ABCD"`) {
		t.Fatalf("device start = %d %s", start.Code, start.Body.String())
	}

	poll := httptest.NewRecorder()
	handler.HandleDevicePoll(poll, httptest.NewRequest(http.MethodPost, "/api/oauth/device/poll", strings.NewReader(`{"provider":"freepi","device_code":"fixture-session"}`)))
	if poll.Code != http.StatusOK || !strings.Contains(poll.Body.String(), `"status":"authorized"`) {
		t.Fatalf("device poll = %d %s", poll.Code, poll.Body.String())
	}
	// X-2: FreePI tokens cannot be refreshed (no refresher registered, ~15 min
	// lifetime), so a stored refresh_token only makes the background loop
	// select the row every tick and fail. The connection must be access-only
	// and carry a re-login hint instead.
	var data string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE provider = 'freepi' LIMIT 1`).Scan(&data); err != nil {
		t.Fatalf("read freepi connection: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(data), &parsed); err != nil {
		t.Fatalf("parse freepi connection data: %v", err)
	}
	if _, hasRefresh := parsed["refreshToken"]; hasRefresh {
		t.Error("freepi connection stored a refreshToken it cannot use; the background loop errors every tick (X-2)")
	}
	if parsed["accessTokenOnly"] != true {
		t.Errorf("freepi connection missing accessTokenOnly=true: %v", parsed["accessTokenOnly"])
	}
	if hint, _ := parsed["reloginRequired"].(string); hint == "" {
		t.Error("freepi connection missing the re-login hint")
	}
}

func TestHandleDeviceStart_qoderLocal(t *testing.T) {
	// Qoder start is fully local (no network): PKCE + nonce + URLs.
	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("POST", "/api/oauth/device/start", strings.NewReader(`{"provider":"qoder"}`))
	rec := httptest.NewRecorder()
	handler.HandleDeviceStart(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"device_code":`, `"user_code":`, `qoder.com/device/selectAccounts`,
		`"interval":2`, `"session":`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("missing %q: %s", want, rec.Body.String())
		}
	}
}

func TestHandleDeviceStart_bad(t *testing.T) {
	handler := NewOAuthHandler(nil)
	for _, payload := range []string{`{"provider":"google"}`, `{"provider":"kiro","region":"evil;id"}`} {
		req := httptest.NewRequest("POST", "/api/oauth/device/start", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		handler.HandleDeviceStart(rec, req)
		if rec.Code == http.StatusOK {
			t.Errorf("expected error for %s, got %s", payload, rec.Body.String())
		}
	}
}

func TestCodeBuddyPollCapturesExpiresIn(t *testing.T) {
	original := deviceClient.Transport
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Host != "copilot.tencent.com" {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		_, _ = rec.WriteString(`{"code":0,"data":{"accessToken":"access","refreshToken":"refresh","expiresIn":3600}}`)
		return rec.Result(), nil
	})
	t.Cleanup(func() { deviceClient.Transport = original })

	tokens, err := codebuddyPoll(t.Context(), "codebuddy-cn", "device-state")
	if err != nil {
		t.Fatalf("codebuddyPoll: %v", err)
	}
	if tokens.access != "access" || tokens.refresh != "refresh" || tokens.expiresIn != 3600 {
		t.Fatalf("tokens = %+v", tokens)
	}
}

func TestSaveDeviceConnectionCodeBuddyPersistsExpiry(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	handler := NewOAuthHandler(db.NewRepo(database))
	before := time.Now()
	conn, err := handler.saveDeviceConnection("codebuddy-cn", deviceTokens{access: "access", refresh: "refresh", expiresIn: 3600})
	if err != nil {
		t.Fatalf("save device connection: %v", err)
	}
	if conn.id == "" {
		t.Fatal("CodeBuddy connection not saved")
	}
	var raw string
	if err := database.QueryRow("SELECT data FROM providerConnections WHERE id = ?", conn.id).Scan(&raw); err != nil {
		t.Fatalf("read connection data: %v", err)
	}
	var data struct {
		ExpiresAt string `json:"expiresAt"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatalf("parse data: %v", err)
	}
	parsed, err := time.Parse(time.RFC3339, data.ExpiresAt)
	if err != nil || parsed.Before(before.Add(59*time.Minute)) {
		t.Fatalf("expiresAt=%q err=%v", data.ExpiresAt, err)
	}
}

func TestHandleDevicePoll_validation(t *testing.T) {
	handler := NewOAuthHandler(nil)
	for _, payload := range []string{`{}`, `{"provider":"qoder"}`, `{"provider":"nope","device_code":"x"}`} {
		req := httptest.NewRequest("POST", "/api/oauth/device/poll", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		handler.HandleDevicePoll(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for %s, got %d", payload, rec.Code)
		}
	}
}

func TestKimiHeaders_deviceId(t *testing.T) {
	h, err := kimiHeaders("dev-1")
	if err != nil {
		t.Fatalf("kimiHeaders: %v", err)
	}
	if h["X-Msh-Device-Id"] != "dev-1" || h["X-Msh-Platform"] != "9router" {
		t.Errorf("bad kimi headers: %v", h)
	}
}

// A failed connection write must not echo the database/upsert error to the
// client; the detail belongs in the log and the response stays generic.
func TestHandleDevicePoll_SaveFailureDoesNotLeakDetail(t *testing.T) {
	database, cleanup := setupTestDB(t)
	handler := NewOAuthHandler(db.NewRepo(database))
	cleanup() // closed database: the connection write fails

	original := deviceClient.Transport
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		if req.URL.Path != "/auth/token" {
			t.Errorf("unexpected FreePI path %s", req.URL.Path)
			rec.WriteHeader(http.StatusNotFound)
			return rec.Result(), nil
		}
		_, _ = rec.WriteString(`{"access_token":"fixture-access","refresh_token":"fixture-refresh","expires_in":899}`)
		return rec.Result(), nil
	})
	t.Cleanup(func() { deviceClient.Transport = original })

	rec := httptest.NewRecorder()
	handler.HandleDevicePoll(rec, httptest.NewRequest(http.MethodPost, "/api/oauth/device/poll",
		strings.NewReader(`{"provider":"freepi","device_code":"fixture-session"}`)))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leak := range []string{"sql:", "database", "save freepi connection", "upsert"} {
		if strings.Contains(strings.ToLower(body), leak) {
			t.Fatalf("client response leaked %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, "Failed to save OAuth connection") {
		t.Fatalf("expected generic save error, got: %s", body)
	}
}

func TestHandleDevicePoll_PendingDoesNotInsert(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	handler := NewOAuthHandler(repo)

	// Qoder poll with nonexistent/unauthorized device code returns pending
	req := httptest.NewRequest("POST", "/api/oauth/device/poll", strings.NewReader(`{"provider":"qoder","device_code":"pending-code","session":{"verifier":"v"}}`))
	rec := httptest.NewRecorder()
	handler.HandleDevicePoll(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	if !strings.Contains(rec.Body.String(), `"status":"pending"`) && !strings.Contains(rec.Body.String(), `"status":"error"`) {
		t.Errorf("expected pending or error status, got: %s", rec.Body.String())
	}

	var count int
	err := repo.RawDB().QueryRow("SELECT COUNT(*) FROM providerConnections").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query providerConnections: %v", err)
	}
	if count != 0 {
		t.Errorf("expected 0 connections inserted while pending, got %d", count)
	}
}

type deviceRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f deviceRoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestHandleDevicePoll_SlowDownInterval(t *testing.T) {
	origTransport := deviceClient.Transport
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(http.StatusOK)
		_, _ = rec.WriteString(`{"error":"slow_down","interval":15}`)
		return rec.Result(), nil
	})
	t.Cleanup(func() { deviceClient.Transport = origTransport })

	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("POST", "/api/oauth/device/poll", strings.NewReader(`{"provider":"github","device_code":"test-code"}`))
	rec := httptest.NewRecorder()
	handler.HandleDevicePoll(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"status":"pending"`) {
		t.Errorf("expected status:pending in %s", body)
	}
	if !strings.Contains(body, `"interval":15`) {
		t.Errorf("expected interval:15 in %s", body)
	}
}
