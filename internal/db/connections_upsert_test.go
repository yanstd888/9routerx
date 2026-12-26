// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"strings"
	"sync"
	"testing"

	"github.com/yanstd888/9routerx/internal/vault"
)

// Concurrent logins for one account used to SELECT-then-INSERT: both saw "no
// row", one INSERT lost the UNIQUE race, and its one-shot token was already
// spent. The atomic upsert must let every goroutine succeed on one row.
func TestUpsertProviderConnectionFullParallelWriters(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = repo.UpsertProviderConnectionFull("conn-race", "p", "oauth", "name", nil, `{"accessToken":"tok"}`)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'conn-race'`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one row for one account, got %d", count)
	}
}

// A payload without refreshToken must not erase the stored one: the old Go
// pre-read raced a concurrent rotation and lost the token.
func TestUpsertProviderConnectionFullKeepsStoredRefreshToken(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if err := repo.UpsertProviderConnectionFull("conn-refresh", "p", "oauth", "name", nil, `{"refreshToken":"refresh-one","accessToken":"old"}`); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if err := repo.UpsertProviderConnectionFull("conn-refresh", "p", "oauth", "name", nil, `{"accessToken":"new"}`); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	conn, err := repo.GetProviderConnectionByID("conn-refresh")
	if err != nil {
		t.Fatalf("read connection: %v", err)
	}
	if !strings.Contains(conn.Data, `"refreshToken":"refresh-one"`) {
		t.Fatalf("stored refresh token lost: %s", conn.Data)
	}
	if !strings.Contains(conn.Data, `"accessToken":"new"`) {
		t.Fatalf("new access token not stored: %s", conn.Data)
	}
}

// Two writers touching different fields of the same payload must both survive.
// The old read-modify-write marshalled a snapshot taken before the other
// writer's update and silently dropped it (a rotated refresh token, for the
// usage refresher).
func TestMutateConnectionDataKeepsConcurrentFields(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if err := repo.UpsertProviderConnectionFull("conn-mutate", "p", "oauth", "name", nil, `{"base":"1"}`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for _, key := range []string{"left", "right"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			for i := range 20 {
				if err := repo.MutateConnectionData("conn-mutate", func(fields map[string]any) error {
					fields[key] = i
					return nil
				}); err != nil {
					errs <- err
					return
				}
			}
		}(key)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("mutate: %v", err)
	}
	conn, err := repo.GetProviderConnectionByID("conn-mutate")
	if err != nil {
		t.Fatalf("read connection: %v", err)
	}
	for _, key := range []string{`"left":`, `"right":`, `"base":"1"`} {
		if !strings.Contains(conn.Data, key) {
			t.Fatalf("field %s lost: %s", key, conn.Data)
		}
	}
}

// Same guarantee with the connection vault enabled: sealing must cover the
// payload as stored, otherwise the merged refresh token is replaced by a
// redacted placeholder for a secret the incoming payload omitted.
func TestUpsertProviderConnectionFullKeepsStoredRefreshTokenWithVault(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)
	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo.SetVault(v)

	if err := repo.UpsertProviderConnectionFull("conn-refresh-vault", "p", "oauth", "name", nil, `{"refreshToken":"refresh-one","accessToken":"old"}`); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if err := repo.UpsertProviderConnectionFull("conn-refresh-vault", "p", "oauth", "name", nil, `{"accessToken":"new"}`); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	conn, err := repo.GetProviderConnectionByID("conn-refresh-vault")
	if err != nil {
		t.Fatalf("read connection: %v", err)
	}
	if !strings.Contains(conn.Data, `"refreshToken":"refresh-one"`) {
		t.Fatalf("stored refresh token lost: %s", conn.Data)
	}
	if !strings.Contains(conn.Data, `"accessToken":"new"`) {
		t.Fatalf("new access token not stored: %s", conn.Data)
	}
}
