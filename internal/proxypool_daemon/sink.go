// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/yanstd888/9routerx/internal/db"
)

// PoolRepo is the slice of *db.Repo the harvester needs, so the daemon does not
// couple to the whole repository for tests.
type PoolRepo interface {
	GetProxyPool(poolID string) (*db.ProxyPool, error)
	InsertProxyPoolWithID(id string, d db.ProxyPoolData, active ...bool) (map[string]any, error)
	UpdateProxyPool(id string, updates map[string]any) error
}

// RepoPoolSink appends alive proxies to one dedicated harvest pool, creating it
// on first use. Keeping harvested entries in their own pool means the operator
// can bind or unbind it deliberately instead of the daemon mutating pools they
// configured by hand.
type RepoPoolSink struct {
	Repo   PoolRepo
	PoolID string // fixed pool id, e.g. "harvested"
}

// Add appends addr to the harvest pool's URL list if not already present.
func (s RepoPoolSink) Add(_ context.Context, addr string) (bool, error) {
	if s.Repo == nil {
		return false, fmt.Errorf("harvest sink: nil repo")
	}
	pool, err := s.Repo.GetProxyPool(s.PoolID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if pool == nil {
		// The pool is created under s.PoolID, never a generated id: the
		// sweeper and later harvests address it by that fixed id.
		_, err := s.Repo.InsertProxyPoolWithID(s.PoolID, db.ProxyPoolData{
			Name:     "Harvested Proxies",
			ProxyURL: addr,
			Type:     "http",
		}, true)
		return err == nil, err
	}
	for _, u := range pool.URLs {
		if u == addr {
			return false, nil
		}
	}
	urls := append(append([]string{}, pool.URLs...), addr)
	if err := s.Repo.UpdateProxyPool(s.PoolID, map[string]any{"urls": urls}); err != nil {
		return false, err
	}
	return true, nil
}
