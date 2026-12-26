// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package importer

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/vault"
)

type sourceFixture struct {
	id       string
	provider string
	authType string
	name     string
	apiKey   string
	active   int
}

const testSecret = "SENTINEL-CREDENTIAL-DO-NOT-PRINT"

func testMasterKey() string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", vault.KeySize)))
}

// writeSourceDB builds a stand-in for %APPDATA%/omniroute/storage.sqlite with
// the real snake_case schema (WAL mode) so the reader is exercised against the
// shape it will actually meet.
func writeSourceDB(t *testing.T, dir string, wal bool, rows []sourceFixture) string {
	t.Helper()
	path := filepath.Join(dir, "storage.sqlite")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if wal {
		if _, err := conn.Exec(`PRAGMA journal_mode=WAL`); err != nil {
			t.Fatal(err)
		}
	}
	_, err = conn.Exec(`CREATE TABLE provider_connections (
		id TEXT PRIMARY KEY, provider TEXT, auth_type TEXT, name TEXT, email TEXT,
		priority INTEGER, is_active INTEGER, api_key TEXT, access_token TEXT,
		refresh_token TEXT, id_token TEXT, provider_specific_data TEXT,
		test_status TEXT, default_model TEXT, display_name TEXT,
		global_priority INTEGER, created_at TEXT, updated_at TEXT)`)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		_, err := conn.Exec(`INSERT INTO provider_connections
			(id, provider, auth_type, name, email, priority, is_active, api_key,
			 provider_specific_data, test_status, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.id, r.provider, r.authType, r.name, "", i, r.active, r.apiKey,
			`{"baseUrl":"https://example.invalid"}`, "ok", "2026-01-01", "2026-01-01")
		if err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func newTargetRepo(t *testing.T, dir string) (*sql.DB, *db.Repo, string) {
	t.Helper()
	t.Setenv(vault.MasterKeyEnv, testMasterKey())
	t.Setenv(vault.PreviousMasterKeyEnv, "")
	path := filepath.Join(dir, "data.sqlite")
	conn, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.EnsureCoreSchema(conn); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(conn)
	repo.SetVault(vault.NewFromEnv())
	return conn, repo, path
}

func countRows(t *testing.T, conn *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func countFiles(t *testing.T, dir, pattern string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// TestReadActiveConnections pins the read-only contract: only is_active=1
// rows are returned, and the source file's bytes are not modified.
func TestReadActiveConnections(t *testing.T) {
	dir := t.TempDir()
	path := writeSourceDB(t, dir, true, []sourceFixture{
		{"a", "tokenharbor", "apikey", "main", testSecret, 1},
		{"b", "tokenharbor", "apikey", "main-2", testSecret, 1},
		{"c", "tokenharbor", "apikey", "disabled", testSecret, 0},
	})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	rows, err := ReadActiveConnections(path)
	if err != nil {
		t.Fatalf("ReadActiveConnections: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("ReadActiveConnections returned %d rows, want 2", len(rows))
	}
	for _, row := range rows {
		if row.IsActive != 1 {
			t.Errorf("row %q is not active", row.ID)
		}
		if row.Provider != "tokenharbor" || row.AuthType != "apikey" {
			t.Errorf("row %q: provider=%q auth=%q", row.ID, row.Provider, row.AuthType)
		}
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("source database changed during a read-only import")
	}
}

// TestImportConnections pins dry-run, real writes and idempotency with
// counts only — no credential value is ever returned or logged.
func TestImportConnections(t *testing.T) {
	cases := []struct {
		name        string
		confirm     bool
		preexisting bool
		wantImport  int
		wantSkip    int
		wantWould   int
		wantRows    int
		wantBackup  bool
	}{
		{"dry-run writes nothing", false, false, 0, 0, 2, 0, false},
		{"dry-run reports existing as skipped", false, true, 0, 2, 0, 2, false},
		{"confirm imports both rows", true, false, 2, 0, 0, 2, true},
		{"confirm is idempotent", true, true, 0, 2, 0, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := writeSourceDB(t, dir, true, []sourceFixture{
				{"a", "tokenharbor", "apikey", "main", testSecret, 1},
				{"b", "tokenharbor", "apikey", "main-2", testSecret, 1},
			})
			conn, _, target := newTargetRepo(t, dir)
			if tc.preexisting {
				for _, id := range []string{connectionTargetID("a"), connectionTargetID("b")} {
					if err := db.NewRepo(conn).CreateProviderConnectionFull(id, "tokenharbor", "apikey", "existing", nil, `{}`); err != nil {
						t.Fatal(err)
					}
				}
			}

			res, err := ImportConnections(context.Background(), ImportOptions{
				SourcePath:   source,
				TargetDBPath: target,
				Confirm:      tc.confirm,
				BackupDir:    filepath.Join(dir, "backups"),
			})
			if err != nil {
				t.Fatalf("ImportConnections: %v", err)
			}
			if res.SourceActive != 2 || res.Imported != tc.wantImport || res.Skipped != tc.wantSkip || res.WouldImport != tc.wantWould {
				t.Fatalf("counts = active:%d imported:%d skipped:%d would:%d, want active:2 imported:%d skipped:%d would:%d",
					res.SourceActive, res.Imported, res.Skipped, res.WouldImport, tc.wantImport, tc.wantSkip, tc.wantWould)
			}
			if got := countRows(t, conn, "providerConnections"); got != tc.wantRows {
				t.Fatalf("providerConnections rows = %d, want %d", got, tc.wantRows)
			}
			gotBackup := countFiles(t, dir, filepath.Join("backups", "pre-omniroute-connections-*.sqlite"))
			if (gotBackup == 1) != tc.wantBackup {
				t.Fatalf("backup files = %d, want backup=%v", gotBackup, tc.wantBackup)
			}
		})
	}
}

// TestImportUses9RouterXEncryption proves the importer goes through the
// gateway's own vault path: the payload column holds no plaintext secret and
// the sealed ciphertext still opens through the repository.
func TestImportUses9RouterXEncryption(t *testing.T) {
	dir := t.TempDir()
	source := writeSourceDB(t, dir, true, []sourceFixture{
		{"enc-1", "tokenharbor", "apikey", "main", testSecret, 1},
	})
	conn, repo, target := newTargetRepo(t, dir)

	res, err := ImportConnections(context.Background(), ImportOptions{
		SourcePath: source, TargetDBPath: target, Confirm: true,
		BackupDir: filepath.Join(dir, "backups"),
	})
	if err != nil {
		t.Fatalf("ImportConnections: %v", err)
	}
	if res.Imported != 1 {
		t.Fatalf("imported = %d, want 1", res.Imported)
	}

	id := connectionTargetID("enc-1")
	var payload, ciphertext string
	if err := conn.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, id).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, testSecret) {
		t.Fatal("plaintext credential leaked into the data column")
	}
	if err := conn.QueryRow(`SELECT secretCiphertext FROM providerConnections WHERE id = ?`, id).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if ciphertext == "" {
		t.Fatal("credential was not sealed into the vault column")
	}
	opened, err := repo.GetProviderConnectionByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || !strings.Contains(opened.Data, testSecret) {
		t.Fatal("sealed credential is not recoverable through the repository")
	}
}

// targetComboName stands in for an operator-chosen combo name; the package
// itself carries no product-name constant.
const targetComboName = "Strongest Combo"

// TestKeepOnlyCombo pins the destructive step's dry-run and idempotency.
func TestKeepOnlyCombo(t *testing.T) {
	cases := []struct {
		name       string
		seed       []string
		confirm    bool
		wantKept   int
		wantCreate int
		wantRemove int
		wantNames  []string
		wantBackup bool
	}{
		{"dry-run changes nothing", []string{targetComboName, "other"}, false, 1, 0, 1, []string{targetComboName, "other"}, false},
		{"confirm removes others", []string{targetComboName, "other", "third"}, true, 1, 0, 2, []string{targetComboName}, true},
		{"confirm creates when missing", []string{"other"}, true, 0, 1, 1, []string{targetComboName}, true},
		{"confirm is idempotent", []string{targetComboName}, true, 1, 0, 0, []string{targetComboName}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			_, repo, _ := newTargetRepo(t, dir)
			for i, name := range tc.seed {
				if err := repo.CreateCombo(fmt.Sprintf("seed-%d", i), name, "", `[]`, ""); err != nil {
					t.Fatal(err)
				}
			}

			res, err := KeepOnlyCombo(context.Background(), repo, ComboOptions{
				KeepName:  targetComboName,
				Confirm:   tc.confirm,
				BackupDir: filepath.Join(dir, "backups"),
			})
			if err != nil {
				t.Fatalf("KeepOnlyCombo: %v", err)
			}
			if res.Kept != tc.wantKept || res.Created != tc.wantCreate || res.Removed != tc.wantRemove {
				t.Fatalf("counts = kept:%d created:%d removed:%d, want kept:%d created:%d removed:%d",
					res.Kept, res.Created, res.Removed, tc.wantKept, tc.wantCreate, tc.wantRemove)
			}
			names := func() []string {
				rows, err := repo.RawDB().QueryContext(context.Background(), `SELECT name FROM combos ORDER BY name`)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = rows.Close() }()
				var names []string
				for rows.Next() {
					var name string
					if err := rows.Scan(&name); err != nil {
						t.Fatal(err)
					}
					names = append(names, name)
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return names
			}()
			if strings.Join(names, ",") != strings.Join(tc.wantNames, ",") {
				t.Fatalf("combos = %v, want %v", names, tc.wantNames)
			}
			gotBackup := countFiles(t, dir, filepath.Join("backups", "pre-omniroute-combos-*.sqlite"))
			if (gotBackup == 1) != tc.wantBackup {
				t.Fatalf("backup files = %d, want backup=%v", gotBackup, tc.wantBackup)
			}
		})
	}
}

// TestKeepOnlyComboRequiresName pins the safety rail: with no target combo
// name the destructive step refuses instead of guessing.
func TestKeepOnlyComboRequiresName(t *testing.T) {
	dir := t.TempDir()
	_, repo, _ := newTargetRepo(t, dir)
	if _, err := KeepOnlyCombo(context.Background(), repo, ComboOptions{Confirm: true}); err == nil {
		t.Fatal("KeepOnlyCombo with empty KeepName returned nil error")
	}
}

// TestKeepOnlyComboCreatedStrategy pins the default strategy of a combo the
// importer creates: `intelligence`, which ranks the member list by the model
// intelligence table at request time.
func TestKeepOnlyComboCreatedStrategy(t *testing.T) {
	dir := t.TempDir()
	_, repo, _ := newTargetRepo(t, dir)
	if _, err := KeepOnlyCombo(context.Background(), repo, ComboOptions{
		KeepName: "Ranked Ladder", Confirm: true, BackupDir: filepath.Join(dir, "backups"),
	}); err != nil {
		t.Fatalf("KeepOnlyCombo: %v", err)
	}
	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	strat, ok := settings.ComboStrategies["Ranked Ladder"]
	if !ok {
		t.Fatalf("comboStrategies has no entry for the created combo: %+v", settings.ComboStrategies)
	}
	if strat.Strategy != "intelligence" {
		t.Fatalf("combo strategy = %q, want intelligence for the created combo", strat.Strategy)
	}
}
