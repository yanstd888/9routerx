package freemilk

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAccountHeaders(t *testing.T) {
	for _, tt := range []struct {
		name, device, token string
		count               int
	}{
		{"public", "", "", 5}, {"exchange", "unit-device", "", 6}, {"profile", "unit-device", "unit-access", 7},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			applyAccountHeaders(req, tt.device, tt.token)
			want := map[string]string{"Accept": "application/json", "Accept-Language": "en-US,en;q=0.9", "User-Agent": UserAgent, "X-Client-Type": ClientType, "X-App-Version": AppVersion, "X-Device-Id": tt.device}
			if tt.token != "" {
				want["Authorization"] = "Bearer " + tt.token
			}
			if len(req.Header) != tt.count {
				t.Errorf("header count = %d", len(req.Header))
			}
			for key, val := range want {
				if req.Header.Get(key) != val {
					t.Errorf("unexpected %s", key)
				}
			}
		})
	}
}

func TestAccountAPI(t *testing.T) {
	SetEnabled(false)
	t.Cleanup(func() { SetEnabled(false) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !Enabled() {
			t.Error("disabled client made a request")
		}
		if r.Header.Get("X-Device-Id") != "device" {
			t.Error("device changed")
		}
		if r.Method == http.MethodGet && r.Header.Get("Authorization") != "Bearer fresh" {
			t.Error("missing refreshed authorization")
		}
		switch r.URL.Path {
		case "/auth/refresh":
			raw, err := io.ReadAll(r.Body)
			if err != nil || r.Method != http.MethodPost || string(raw) != `{"refresh_token":"fixture"}` || r.Header.Get("Authorization") != "" {
				t.Error("unexpected refresh request")
			}
			io.WriteString(w, `{"access_token":"fresh","expires_in":1800}`)
		case "/auth/models":
			io.WriteString(w, `{"models":[{"id":"a","mode":"m","api_format":"chat_completions"},{"id":"b","mode":"x","api_format":"messages"},{"mode":"m","api_format":"chat_completions"},{"id":"c","api_format":"chat_completions"}]}`)
		case "/auth/me/balance":
			io.WriteString(w, `{"daily_allowance":20,"periodic_free_balance":15}`)
		default:
			t.Error("unexpected endpoint")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := Client{HTTP: server.Client(), BaseURL: server.URL}
	cred := Credential{DeviceID: "device", RefreshToken: "fixture", AccessToken: "old", ExpiresAt: time.Now().Add(-time.Minute)}
	if _, err := client.Refresh(t.Context(), cred); !errors.Is(err, ErrDisabled) {
		t.Fatal("refresh must fail closed")
	}
	SetEnabled(true)
	if !cred.NeedsRefresh(time.Now()) {
		t.Error("expired credential accepted")
	}
	fresh, err := client.Refresh(t.Context(), cred)
	if err != nil || fresh.AccessToken != "fresh" || fresh.RefreshToken != cred.RefreshToken || fresh.NeedsRefresh(time.Now()) {
		t.Fatal("refresh failed to retain session fields")
	}
	raw, err := fresh.Encode()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCredential(raw)
	if err != nil || decoded.DeviceID != cred.DeviceID || decoded.Format != CredentialFormat {
		t.Fatal("session round trip failed")
	}
	models, err := client.HostedCatalog(t.Context(), fresh)
	if err != nil || len(models) != 1 || models[0].ID != "a" || models[0].Mode != "m" || !models[0].Reasoning {
		t.Fatal("wrong chat catalog")
	}
	balance, err := client.Balance(t.Context(), fresh)
	if err != nil || balance.DailyAllowance != 20 || balance.PeriodicFreeBalance != 15 {
		t.Error("invalid balance")
	}
}

func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"allowance", 402, `{"detail":"allowance reached"}`, 429}, {"sips", 400, "Out of sips", 429}, {"quota", 500, "Quota exceeded", 429}, {"insufficient", 403, "insufficient", 429}, {"client", 403, "unsupported client", 403}, {"unauthorized", 401, "rejected", 401},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := Classify(tt.status, []byte(tt.body)); err.Status != tt.want {
				t.Errorf("status %d, want %d", err.Status, tt.want)
			}
		})
	}
}
