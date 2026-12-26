// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"database/sql"
	"sync"
	"sync/atomic"
	"time"
)

// Repo wraps the SQLite handle and groups all persistence queries.
//
// The queries live in files named after the table they touch, so this file
// holds only the type every reader hangs off:
//
//	apikeys.go        apiKeys
//	connections.go    providerConnections
//	providernodes.go  providerNodes
//	combos.go         combos
//	aliases.go        kv scopes: modelAliases, customModels
type Repo struct {
	db *sql.DB

	// activePoolIDs caches ActivePoolIDs. It lives on the Repo rather than in
	// package state because the answer belongs to one database: two Repos over
	// different handles would otherwise read each other's pool list.
	activePoolIDs atomic.Value // *[]string
	// jbRules caches the resolved jailbreak configuration (exact bindings,
	// presets, keyword and exclude rules) as one immutable snapshot, so a
	// request resolves injection without querying or compiling anything.
	// Every jailbreak write stores nil to invalidate it. Like activePoolIDs
	// it lives on the Repo because the answer belongs to one database.
	jbRules atomic.Value // *jailbreakRuleset
	// jbBuild serialises snapshot rebuilds so concurrent first requests after
	// a write build it once.
	jbBuild sync.Mutex
	// settingsCache holds the parsed settings row. It lives on the Repo for
	// the same reason activePoolIDs does: the answer belongs to one database.
	settingsCache atomic.Pointer[cachedSettings]
	// vault is the optional credential vault. It is stored rather than held by
	// value so a key rotation can swap the live vault without touching any
	// reader that already captured a *Repo. A nil value means "no vault", which
	// is every install that never set ROUTER_MASTER_KEY.
	vault atomic.Value // *vault.Vault
	// budgetColsOnce/budgetCols cache whether the apiKeys table carries the
	// F-2 budget columns. The answer is a property of the schema, which does
	// not change while the process runs, and the probe sits on the dashboard's
	// boot path — so it runs once, like settingsCache.
	budgetColsProbe schemaProbe
	// perKeyColsOnce/perKeyCols cache whether the apiKeys table carries the
	// serenhope per-key governance columns (dailyCostLimit and friends). The
	// answer is a property of the schema like budgetCols, so it probes once
	// per Repo and every key read afterward picks the matching column list.
	perKeyColsProbe schemaProbe
	// usageTeamColOnce/usageTeamCol cache whether usageHistory carries the
	// tenant cost-center column (billingTeamId). InsertUsageHistory stamps it
	// when present and drops the stamp when not, the same degradation the
	// quotaResetId readers use for a database the additive pass never reached.
	usageTeamColProbe schemaProbe
	// usageComboColOnce/usageComboCol cache whether usageHistory carries the
	// combo budget attribution column (comboName). The insert stamps it when
	// present and drops the stamp when not, the same degradation the
	// billingTeamId column uses on a schema the additive pass never reached.
	usageComboColProbe schemaProbe
	// combosBudgetOnce/combosBudgetCols cache whether the combos table
	// carries the N3 spending-ceiling columns; every combos read picks its
	// column list by the answer instead of failing on a hand-built fixture.
	combosBudgetProbe schemaProbe
	// apiKeyUsageMu guards the batched per-key usage counters
	// (apiKeyUsagePending) that RecordApiKeyUsage aggregates between flushes.
	// It lives on the Repo for the same reason settingsCache does: the pending
	// increments belong to one database.
	apiKeyUsageMu      sync.Mutex
	apiKeyUsagePending map[string]*apiKeyUsageDelta
	// guardrailPolicyGen bumps on every guardrail policy write, so a policy
	// resolution cached by the chat path can tell its answer predates the
	// write without polling the table on every request.
	guardrailPolicyGen atomic.Uint64
	// settingsGen bumps on every settings write. The per-request settings
	// reads below (guardrail kill-switch, global rate-limit fallback) cache
	// their answer against it, so a write lands on the next read instead of
	// after the TTL.
	settingsGen           atomic.Uint64
	guardrailsEnabledSnap atomic.Pointer[settingsFlagSnapshot]
	rateLimitDefaultsSnap atomic.Pointer[rateLimitDefaultsSnapshot]
}

// cachedSettings is one parsed settings row and the row content it was
// parsed from.
type cachedSettings struct {
	raw   string
	value *SettingsData
}

// nowUTC is the timestamp format every connection write stamps.
func nowUTC() string { return time.Now().UTC().Format(time.RFC3339) }

// NewRepo creates a new repository instance using the provided SQL database connection.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

// RawDB returns the underlying *sql.DB connection for direct queries.
func (r *Repo) RawDB() *sql.DB {
	return r.db
}
