package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/vault"
)

// A device-flow login is a credential write like any other: on a vault-enabled
// install the tokens must land in the sealed columns, not in `data`.
func TestDeviceConnectionIsSealedAtRest(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := db.NewRepo(database)
	repo.SetVault(v)
	h := NewOAuthHandler(repo)

	conn, err := h.saveDeviceConnection("testprovider", deviceTokens{
		access:  "access-secret",
		refresh: "refresh-secret",
		email:   "user@example.com",
	})
	if err != nil {
		t.Fatalf("save device connection: %v", err)
	}
	if conn.id == "" {
		t.Fatal("device connection was not saved")
	}

	var raw string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, conn.id).Scan(&raw); err != nil {
		t.Fatalf("read stored data: %v", err)
	}
	if strings.Contains(raw, "access-secret") || strings.Contains(raw, "refresh-secret") {
		t.Errorf("credentials stored in the clear: %s", raw)
	}

	got, err := repo.GetProviderConnectionByID(conn.id)
	if err != nil || got == nil {
		t.Fatalf("read connection back: %v", err)
	}
	if !strings.Contains(got.Data, "access-secret") || !strings.Contains(got.Data, "refresh-secret") {
		t.Errorf("hydrated data lost the credentials: %s", got.Data)
	}
}

// The Freebuff poll saves its token through the same raw write, so it needs
// the same sealing: a vault-enabled install must not keep it in `data`.
func TestFreebuffConnectionIsSealedAtRest(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := db.NewRepo(database)
	repo.SetVault(v)

	const token = "fb_token_seal_123456789abcdef"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"authorized","authToken":"` + token + `","email":"seal@freebuff.com"}`))
	}))
	defer upstream.Close()
	oldURL := freebuffAuthBaseURL
	freebuffAuthBaseURL = upstream.URL
	defer func() { freebuffAuthBaseURL = oldURL }()

	req := httptest.NewRequest(http.MethodPost, "/api/oauth/freebuff/poll", strings.NewReader(`{"fingerprintId":"fp","fingerprintHash":"hash"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	NewOAuthHandler(repo).HandleFreebuffPoll(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("freebuff poll = %d %s", rec.Code, rec.Body.String())
	}

	connID := "fb-" + shortHash(token)
	var raw string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, connID).Scan(&raw); err != nil {
		t.Fatalf("read stored data: %v", err)
	}
	if strings.Contains(raw, token) {
		t.Errorf("Freebuff token stored in the clear: %s", raw)
	}
	got, err := repo.GetProviderConnectionByID(connID)
	if err != nil || got == nil {
		t.Fatalf("read connection back: %v", err)
	}
	if !strings.Contains(got.Data, token) {
		t.Errorf("hydrated data lost the Freebuff token: %s", got.Data)
	}
}
