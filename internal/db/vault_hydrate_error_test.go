// 9RouterX — fork regression tests.
package db

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/vault"
)

// TestHydrateContextSurfacesReadError: a sealed-credential read failure
// must return an error (and hydrate logs it), never degrade silently to
// "no sealed credentials" and dispatch the lane without its token.
func TestHydrateContextSurfacesReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()
	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := NewRepo(database)
	repo.SetVault(v)
	if err := database.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	conn := &models.ProviderConnection{ID: "conn-x", Provider: "antigravity", Data: `{}`}
	if err := repo.hydrateContext(context.Background(), conn); err == nil {
		t.Fatal("hydrateContext on closed db: want error, got nil (swallowed)")
	}
}

// TestHydrateSurfacesReadError: the no-deadline hydrate used by the
// by-name reader must return the sealed-read error to its caller, not
// only log it and hand back a credential-less row.
func TestHydrateSurfacesReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()
	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := NewRepo(database)
	repo.SetVault(v)
	if err := database.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	conn := &models.ProviderConnection{ID: "conn-x", Provider: "antigravity", Data: `{}`}
	if err := repo.hydrate(conn); err == nil {
		t.Fatal("hydrate on closed db: want error, got nil (swallowed)")
	}
}
