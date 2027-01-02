// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
	"github.com/yanstd888/9routerx/internal/vault"

	json "github.com/yanstd888/9routerx/internal/fastjson"
)

// A refresh persists fresh provider tokens; with the vault enabled they must be
// sealed, not written in clear through a raw UPDATE.
func TestOAuthRefreshSealsPersistedTokens(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	v, err := vault.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo.SetVault(v)

	const provider = "seal-test-provider"
	oauth.Register(provider, func(ctx context.Context, p *oauth.Params) (*oauth.TokenResult, error) {
		return &oauth.TokenResult{AccessToken: "fresh-access-secret", RefreshToken: "fresh-refresh-secret", ExpiresIn: 3600}, nil
	})
	t.Cleanup(func() { oauth.Unregister(provider) })

	data, _ := json.Marshal(map[string]any{
		"accessToken":  "old-access-secret",
		"refreshToken": "old-refresh-secret",
		"expiresAt":    time.Now().Add(-time.Hour).Format(time.RFC3339),
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-seal', ?, 'oauth', 'OAuth', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		provider, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	h := NewChatHandler(repo)
	if _, err := h.refreshOAuthLocked(context.Background(), "conn-seal", "old-access-secret"); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	var raw string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = 'conn-seal'`).Scan(&raw); err != nil {
		t.Fatalf("read back: %v", err)
	}
	for _, secret := range []string{"fresh-access-secret", "fresh-refresh-secret"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("refreshed credential stored in cleartext: %s", raw)
		}
	}
	for _, slot := range []string{db.SlotToken, db.SlotRefresh} {
		wrapped, ct, ok, err := repo.GetConnectionSealed("conn-seal", slot)
		if err != nil {
			t.Fatalf("sealed %s: %v", slot, err)
		}
		if !ok || wrapped == "" || ct == "" {
			t.Errorf("slot %s was not sealed", slot)
		}
	}
}
