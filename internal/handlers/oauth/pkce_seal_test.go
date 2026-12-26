// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/dbtest"
	"github.com/yanstd888/9routerx/internal/vault"
)

// The PKCE exchange persists access and refresh tokens; with the vault enabled
// they must be sealed like every other connection write, not stored in clear.
func TestPersistConnectionSealsCredentials(t *testing.T) {
	sqlDB, err := db.OpenDatabase(filepath.Join(t.TempDir(), "pkce-seal.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := dbtest.CreateTables(sqlDB); err != nil {
		t.Fatalf("create tables: %v", err)
	}
	repo := db.NewRepo(sqlDB)
	v, err := vault.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo.SetVault(v)
	h := NewOAuthHandler(repo)

	if err := h.persistConnection("conn-pkce", "test-provider", "PKCE", map[string]any{
		"apiKey":       "pkce-access-secret",
		"accessToken":  "pkce-access-secret",
		"refreshToken": "pkce-refresh-secret",
	}); err != nil {
		t.Fatalf("persist insert: %v", err)
	}
	assertNoCleartext(t, sqlDB, "conn-pkce", "pkce-access-secret", "pkce-refresh-secret")

	// The update branch (an existing row) has the same rule.
	if err := h.persistConnection("conn-pkce", "test-provider", "PKCE", map[string]any{
		"accessToken": "pkce-second-access-secret",
	}); err != nil {
		t.Fatalf("persist update: %v", err)
	}
	assertNoCleartext(t, sqlDB, "conn-pkce", "pkce-second-access-secret")
}

func assertNoCleartext(t *testing.T, sqlDB *sql.DB, id string, secrets ...string) {
	t.Helper()
	var raw string
	if err := sqlDB.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatalf("read connection: %v", err)
	}
	for _, secret := range secrets {
		if strings.Contains(raw, secret) {
			t.Fatalf("credential stored in cleartext: %s", raw)
		}
	}
}
