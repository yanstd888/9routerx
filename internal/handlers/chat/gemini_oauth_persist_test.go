// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"

	json "github.com/yanstd888/9routerx/internal/fastjson"
)

// seedUnpersistableConnection stores an expired OAuth connection and makes
// every UPDATE on providerConnections fail, so the rotated token cannot be
// written back.
func seedUnpersistableConnection(t *testing.T, provider string) (*ChatHandler, func()) {
	t.Helper()
	database, cleanup := setupChatTestDB(t)
	repo := db.NewRepo(database)

	data, _ := json.Marshal(map[string]any{
		"accessToken":  "old-access-secret",
		"refreshToken": "old-refresh-secret",
		"expiresAt":    time.Now().Add(-time.Hour).Format(time.RFC3339),
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-persist', ?, 'oauth', 'OAuth', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		provider, string(data)); err != nil {
		cleanup()
		t.Fatalf("seed connection: %v", err)
	}
	if _, err := database.Exec(`CREATE TRIGGER refuse_conn_update BEFORE UPDATE ON providerConnections
		BEGIN SELECT RAISE(ABORT, 'persist refused'); END`); err != nil {
		cleanup()
		t.Fatalf("create trigger: %v", err)
	}
	return NewChatHandler(repo), cleanup
}

// A caller that cancels while the exchange is in flight must not lose the
// rotated credential: the flight persists it under its detached context.
func TestOAuthRefreshPersistsRotatedTokenAfterCallerCancel(t *testing.T) {
	const provider = "persist-cancel-provider"
	oauth.ResetRefreshCache()
	t.Cleanup(func() {
		oauth.Unregister(provider)
		oauth.ResetRefreshCache()
	})
	started := make(chan struct{})
	release := make(chan struct{})
	oauth.Register(provider, func(ctx context.Context, p *oauth.Params) (*oauth.TokenResult, error) {
		close(started)
		<-release
		return &oauth.TokenResult{AccessToken: "rotated-access-secret", RefreshToken: "rotated-refresh-secret", ExpiresIn: 3600}, nil
	})

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	data, _ := json.Marshal(map[string]any{
		"accessToken":  "old-access-secret",
		"refreshToken": "old-refresh-secret",
		"expiresAt":    time.Now().Add(-time.Hour).Format(time.RFC3339),
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-cancel', ?, 'oauth', 'OAuth', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		provider, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	h := NewChatHandler(repo)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.refreshOAuthLocked(ctx, "conn-cancel", "old-access-secret")
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("caller error = %v, want context canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller did not return after cancel")
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	var raw string
	for time.Now().Before(deadline) {
		_ = database.QueryRow(`SELECT data FROM providerConnections WHERE id = 'conn-cancel'`).Scan(&raw)
		var stored map[string]any
		if json.Unmarshal([]byte(raw), &stored) == nil &&
			stored["accessToken"] == "rotated-access-secret" &&
			stored["refreshToken"] == "rotated-refresh-secret" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("rotated credential was not persisted after caller cancel; stored: %s", raw)
}

// The upstream exchange already spent the single-use refresh token. A failed
// write-back must be reported, never answered as a durable refresh.
func TestOAuthRefreshReportsPersistFailure(t *testing.T) {
	const provider = "persist-fail-provider"
	oauth.Register(provider, func(ctx context.Context, p *oauth.Params) (*oauth.TokenResult, error) {
		return &oauth.TokenResult{AccessToken: "rotated-access-secret", RefreshToken: "rotated-refresh-secret", ExpiresIn: 3600}, nil
	})
	t.Cleanup(func() { oauth.Unregister(provider) })

	t.Run("lazy", func(t *testing.T) {
		h, cleanup := seedUnpersistableConnection(t, provider)
		defer cleanup()
		res, err := h.refreshOAuthLocked(context.Background(), "conn-persist", "old-access-secret")
		if err == nil {
			t.Fatal("refresh reported success although the rotated token could not be persisted")
		} else if !strings.Contains(err.Error(), "conn-persist") {
			t.Fatalf("error does not name the connection: %v", err)
		}
		if res.token != "rotated-access-secret" {
			t.Fatalf("rotated token not kept for the current request: %q", res.token)
		}
	})

	t.Run("forced", func(t *testing.T) {
		h, cleanup := seedUnpersistableConnection(t, provider)
		defer cleanup()
		token, _, err := h.forceRefreshOAuthToken("conn-persist")
		if err == nil {
			t.Fatal("forced refresh reported success although the rotated token could not be persisted")
		}
		if token != "rotated-access-secret" {
			t.Fatalf("rotated token not kept for the current request: %q", token)
		}
	})

	t.Run("forced standard fallback", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"std-access-secret","expires_in":3600,"token_type":"Bearer"}`))
		}))
		defer srv.Close()
		const stdProvider = "persist-fail-standard-provider"
		providers.KnownOAuthConfigs[stdProvider] = providers.OAuthClientConfig{
			ClientID: "test-client", ClientSecret: "test-secret", TokenURL: srv.URL,
		}
		t.Cleanup(func() { delete(providers.KnownOAuthConfigs, stdProvider) })

		h, cleanup := seedUnpersistableConnection(t, stdProvider)
		defer cleanup()
		// NewChatHandler registered a standard refresher for stdProvider from
		// KnownOAuthConfigs; drop it so the forced refresh falls back to the
		// standard OAuth2 path and exercises the fallback write-back.
		oauth.Unregister(stdProvider)
		t.Cleanup(func() { oauth.Unregister(stdProvider) })

		token, _, err := h.forceRefreshOAuthToken("conn-persist")
		if err == nil {
			t.Fatal("standard fallback reported success although the token could not be persisted")
		} else if !strings.Contains(err.Error(), "persist refreshed OAuth token") {
			t.Fatalf("error does not identify the persistence failure: %v", err)
		}
		if token != "std-access-secret" {
			t.Fatalf("rotated token not kept for the current request: %q", token)
		}
	})
}
