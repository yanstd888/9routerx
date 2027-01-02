// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// Add must keep writing into one harvest pool: the pool is created under the
// fixed PoolID, so the next Add finds it instead of inserting another row.
func TestRepoPoolSinkAddKeepsOneHarvestPool(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "sink.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.EnsureCoreSchema(database); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	repo := db.NewRepo(database)
	sink := RepoPoolSink{Repo: repo, PoolID: "harvested"}

	for _, addr := range []string{"http://127.0.0.1:8001", "http://127.0.0.1:8002"} {
		added, err := sink.Add(context.Background(), addr)
		if err != nil {
			t.Fatalf("Add(%s): %v", addr, err)
		}
		if !added {
			t.Fatalf("Add(%s) = false, want true", addr)
		}
	}

	pools, err := repo.ListProxyPools()
	if err != nil {
		t.Fatalf("list pools: %v", err)
	}
	if len(pools) != 1 {
		t.Fatalf("pool rows = %d, want 1", len(pools))
	}
	pool, err := repo.GetProxyPool("harvested")
	if err != nil {
		t.Fatalf("get pool: %v", err)
	}
	if len(pool.URLs) != 2 {
		t.Fatalf("pool urls = %v, want both harvested proxies", pool.URLs)
	}
}
