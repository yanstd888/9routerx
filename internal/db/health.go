// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import "database/sql"

// IsProviderHealthy checks whether at least one active connection for the given
// provider exists without an active modelLock_<model>. Returns true when no
// connections exist (optimistic default for no-auth providers).
// Delegates to Repo to avoid duplicating model lock logic.
func IsProviderHealthy(database *sql.DB, provider, model string) bool {
	return NewRepo(database).IsProviderAvailable(provider, model)
}
