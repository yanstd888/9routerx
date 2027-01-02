// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// A non-2xx poll body is an error, not a verdict: a gateway error page that
// happens to carry a data payload with status "ready" must never be reported
// as a completed login.
func TestZcodePollRejectsNon2xxBody(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"pending", http.StatusOK, `{"data":{"status":"pending"}}`, false},
		{"non-2xx with ready payload", http.StatusBadGateway, `{"data":{"status":"ready","token":"jwt"}}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := deviceClient.Transport
			t.Cleanup(func() { deviceClient.Transport = orig })
			t.Setenv("ZCODE_OAUTH_ORIGIN", "https://zcode.test")
			deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})

			tok, err := zcodePollContext(context.Background(), "zcode", "flow-1",
				map[string]any{"pollToken": "poll-token"})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("non-2xx poll body accepted: access=%q", tok.access)
				}
				return
			}
			if err != nil {
				t.Fatalf("pending poll returned an error: %v", err)
			}
			if tok.access != "" {
				t.Fatalf("pending poll returned tokens: %q", tok.access)
			}
		})
	}
}

// A non-2xx poll error must not be reclassified as pending by the shared
// devicePoll message matching even when the error body mentions "pending".
func TestDevicePollZcodeRejectsNon2xxEvenWhenBodySaysPending(t *testing.T) {
	orig := deviceClient.Transport
	t.Cleanup(func() { deviceClient.Transport = orig })
	t.Setenv("ZCODE_OAUTH_ORIGIN", "https://zcode.test")
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadGateway,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"data":{"status":"ready","token":"jwt"},"message":"pending"}`)),
		}, nil
	})

	_, status, errMsg := devicePoll(context.Background(), "zcode", "flow-1",
		map[string]any{"pollToken": "poll-token"})
	if status != "error" {
		t.Fatalf("status = %q, want error", status)
	}
	if errMsg == "" {
		t.Fatal("expected error message for non-2xx poll response")
	}
}

// A re-login mints a new plan JWT and bumps token_version, which kills the
// previously stored credential. Keying the connection on the token hash would
// leave the old row active and rotation would keep dialling a dead token, so
// the row must be reused by account and keep its device identity.
func TestSaveDeviceConnectionZcode_reusesAccountRowAndIdentity(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	handler := NewOAuthHandler(db.NewRepo(database))

	first, err := handler.saveDeviceConnection("zcode", deviceTokens{
		access: "plan-jwt-one",
		email:  "user@example.com",
		extra: map[string]any{
			"deviceId":    "dev-1",
			"sessionSeed": "seed-1",
			"accountUUID": "acct-1",
		},
	})
	if err != nil {
		t.Fatalf("first login: %v", err)
	}
	if first.id == "" {
		t.Fatal("first login inserted no connection")
	}

	second, err := handler.saveDeviceConnection("zcode", deviceTokens{
		access: "plan-jwt-two",
		email:  "user@example.com",
		extra: map[string]any{
			"deviceId":    "dev-2",
			"sessionSeed": "seed-2",
			"accountUUID": "acct-1",
		},
	})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if second.id != first.id {
		t.Fatalf("re-login created a second row: %q vs %q", second.id, first.id)
	}

	var count int
	if err := database.QueryRow(
		"SELECT COUNT(*) FROM providerConnections WHERE provider = 'zcode'").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one zcode row after re-login, got %d", count)
	}

	var raw string
	if err := database.QueryRow(
		"SELECT data FROM providerConnections WHERE id = ?", first.id).Scan(&raw); err != nil {
		t.Fatalf("read data: %v", err)
	}
	var data struct {
		APIKey               string         `json:"apiKey"`
		ProviderSpecificData map[string]any `json:"providerSpecificData"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatalf("parse data: %v", err)
	}
	if data.APIKey != "plan-jwt-two" {
		t.Errorf("expected the newest plan JWT, got %q", data.APIKey)
	}
	if got, _ := data.ProviderSpecificData["deviceId"].(string); got != "dev-1" {
		t.Errorf("device identity was replaced: %q", got)
	}
	if got, _ := data.ProviderSpecificData["sessionSeed"].(string); got != "seed-1" {
		t.Errorf("session seed was replaced: %q", got)
	}
}

// Accounts must stay independent: a second z.ai account gets its own row.
func TestSaveDeviceConnectionZcode_separateAccountsStaySeparate(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	handler := NewOAuthHandler(db.NewRepo(database))

	a, err := handler.saveDeviceConnection("zcode", deviceTokens{access: "jwt-a", email: "a@example.com"})
	if err != nil {
		t.Fatalf("save a: %v", err)
	}
	b, err := handler.saveDeviceConnection("zcode", deviceTokens{access: "jwt-b", email: "b@example.com"})
	if err != nil {
		t.Fatalf("save b: %v", err)
	}
	if a.id == "" || b.id == "" || a.id == b.id {
		t.Fatalf("expected two distinct rows, got %q and %q", a.id, b.id)
	}
	var count int
	if err := database.QueryRow(
		"SELECT COUNT(*) FROM providerConnections WHERE provider = 'zcode' AND isActive = 1").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected both accounts active, got %d", count)
	}
}
