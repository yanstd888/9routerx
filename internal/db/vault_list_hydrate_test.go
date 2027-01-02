// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/vault"
)

// TestVaultListHydratesTheCredential pins the list query's hydration.
//
// The single-row readers open the sealed columns before they hand a row back,
// so a caller reading a connection by id sees its credential. The list query
// did not, so every caller that read the credential from a listed row — the
// chat path's connection selection, the dashboard's credential check, the
// Gemini Web rotation loop — saw an empty credential while the row itself was
// perfectly usable. A sealed install would have dispatched every request
// without its key.
func TestVaultListHydratesTheCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()

	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := NewRepo(database)
	repo.SetVault(v)

	const connID = "conn-list-hydrate"
	const credential = "sk-list-hydrate-value"
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections
		 (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, 'gemini-web', 'cookie', 'test', 1, 1, ?, ?, ?)`,
		connID, `{"apiKey":"`+credential+`"}`, now, now,
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	if _, err := repo.MigratePlaintextCredentials(context.Background(), path); err != nil {
		t.Fatalf("migrate plaintext credentials: %v", err)
	}

	// The credential is not in the data column at rest any more.
	raw := rawConnectionData(t, repo, connID)
	if strings.Contains(raw, credential) {
		t.Fatalf("raw data at rest still contains the credential: %s", raw)
	}

	// The single-row reader hydrates.
	single, err := repo.GetProviderConnectionByID(connID)
	if err != nil {
		t.Fatalf("get connection by ID: %v", err)
	}
	if !strings.Contains(single.Data, credential) {
		t.Fatalf("the single-row reader did not hydrate the credential: %s", single.Data)
	}

	// And so must the list reader.
	listed, err := repo.GetProviderConnections("gemini-web", true)
	if err != nil {
		t.Fatalf("get provider connections: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("listed %d connections, want 1", len(listed))
	}
	if !strings.Contains(listed[0].Data, credential) {
		t.Errorf("the list reader did not hydrate the credential: %s", listed[0].Data)
	}
}

// With no idle pool each checkout closes exactly one connection. Count the
// checkouts on a file database so a per-row read cannot hide behind reuse.
func TestVaultListSingleRead(t *testing.T) {
	repo, _ := migrationEnv(t)
	for _, id := range []string{"a", "b", "c"} {
		if err := repo.CreateProviderConnection(id, "deepseek", "apikey", id, "synthetic-"+id); err != nil {
			t.Fatal(err)
		}
	}
	database := repo.RawDB()
	database.SetMaxIdleConns(0)
	before := database.Stats().MaxIdleClosed
	rows, err := repo.GetProviderConnections("", false)
	if err != nil || len(rows) != 3 {
		t.Fatalf("list = %d rows, err = %v", len(rows), err)
	}
	if got := database.Stats().MaxIdleClosed - before; got != 1 {
		t.Errorf("list used %d database checkouts, want 1", got)
	}
	for _, row := range rows {
		if !strings.Contains(row.Data, "synthetic-"+row.ID) {
			t.Errorf("row %s missing its own credential", row.ID)
		}
	}
}

func TestVaultListLegacyRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"missing slot", "ALTER TABLE providerConnections DROP COLUMN refreshCiphertext"},
		{"null slot", "UPDATE providerConnections SET refreshCiphertext = NULL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := migrationEnv(t)
			if err := repo.CreateProviderConnection("row", "deepseek", "apikey", "row", "synthetic"); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.RawDB().ExecContext(t.Context(), tc.sql); err != nil {
				t.Fatal(err)
			}
			want, err := repo.GetProviderConnectionByID("row")
			if err != nil || want == nil {
				t.Fatalf("read single connection: %v", err)
			}
			got, err := repo.GetProviderConnections("deepseek", true)
			if err != nil || len(got) != 1 || got[0].Data != want.Data {
				t.Fatalf("list differs from single-row read: rows=%d err=%v", len(got), err)
			}
		})
	}
}

func TestListProviderConnectionsByProvider(t *testing.T) {
	repo := openEphemeralSchemaDB(t)
	for _, provider := range []string{"codex", "deepseek", "custom"} {
		if err := repo.CreateProviderConnection(provider, provider, "apikey", provider, "synthetic"); err != nil {
			t.Fatal(err)
		}
	}
	ids := []string{"codex", "deepseek"}
	rows, err := repo.ListProviderConnections(t.Context(), ids, false)
	if err != nil || len(rows) != 2 {
		t.Fatalf("filtered list = %d rows, err = %v", len(rows), err)
	}
	for _, row := range rows {
		if row.Provider == "custom" {
			t.Error("unrelated provider reached the filtered list")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := repo.ListProviderConnections(ctx, ids, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list error = %v, want context.Canceled", err)
	}
	for _, sealed := range []bool{false, true} {
		query := providerConnectionListQuery(len(ids), false, sealed)
		plan := explainQueryPlan(t, repo.RawDB(), query, ids[0], ids[1])
		t.Logf("sealed=%t plan=%v", sealed, plan)
		if !strings.Contains(strings.Join(plan, " "), "SEARCH providerConnections USING INDEX idx_pc_") {
			t.Errorf("provider filter lacks an index seek: %v", plan)
		}
	}
}

// A cancelled request must stop the extra sealed-credential read instead of
// letting hydration run to completion on background context.
func TestVaultHydrateContextPropagatesCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()

	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := NewRepo(database)
	repo.SetVault(v)

	const connID = "conn-hydrate-context"
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections
		 (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, 'gemini-web', 'cookie', 'test', 1, 1, '{}', ?, ?)`,
		connID, now, now,
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	conn, err := repo.GetProviderConnectionByID(connID)
	if err != nil || conn == nil {
		t.Fatalf("get connection: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := repo.hydrateContext(ctx, conn); !errors.Is(err, context.Canceled) {
		t.Fatalf("hydrateContext error = %v, want context.Canceled", err)
	}
}

// CodeRabbit nitpick audit: missingVaultColumns must classify full,
// partial, absent, and look-alike schemas exactly — a partial schema
// retries unsealed, a full schema never does, and a column whose name
// merely contains a sealed name does not count as present.
func TestMissingVaultColumnsClassification(t *testing.T) {
	cases := []struct {
		name    string
		columns string
		want    bool
	}{
		{"absent", "id TEXT", true},
		{"partial", "id TEXT, secretWrappedDEK TEXT, secretCiphertext TEXT", true},
		{"look-alike names only", "id TEXT, secretCiphertextOld TEXT, tokenCiphertext2 TEXT", true},
		{"full", "id TEXT, " + sealedColumns, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, cleanup := setupTestDBAt(t, filepath.Join(t.TempDir(), "data.sqlite"))
			defer cleanup()
			if _, err := database.Exec(`DROP TABLE providerConnections`); err != nil {
				t.Fatal(err)
			}
			if _, err := database.Exec(`CREATE TABLE providerConnections (` + tc.columns + `)`); err != nil {
				t.Fatal(err)
			}
			repo := NewRepo(database)
			if got := repo.missingVaultColumns(context.Background()); got != tc.want {
				t.Errorf("missingVaultColumns(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
