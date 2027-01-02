// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package modelhealth

import (
	"path/filepath"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// TestRepoStoreDisabledModelsRejectsMalformed pins that a malformed row is an
// error instead of an empty list: callers read-modify-write, so an empty read
// silently drops every other disabled model on the next save.
func TestRepoStoreDisabledModelsRejectsMalformed(t *testing.T) {
	conn, err := db.OpenDatabase(filepath.Join(t.TempDir(), "modelhealth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := db.EnsureCoreSchema(conn); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(conn)
	store := RepoStore{Repo: repo}

	if err := repo.SetKV("disabledModels", "p", `{"disabledModels":["legacy"]}`); err != nil {
		t.Fatal(err)
	}
	if ids, err := store.DisabledModels("p"); err == nil {
		t.Fatalf("malformed = (%v, nil), want an error", ids)
	}

	if err := repo.SetKV("disabledModels", "p", `["a","b"]`); err != nil {
		t.Fatal(err)
	}
	ids, err := store.DisabledModels("p")
	if err != nil || len(ids) != 2 {
		t.Fatalf("valid = (%v, %v), want two ids", ids, err)
	}
}
