// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"slices"
	"strings"
	"sync"
	"time"
)

// UpdateProviderConnection updates a provider connection's name, priority, isActive, data, and updatedAt.
// priority is a pointer so a NULL priority stays NULL: coercing it to 0 would
// sort the row ahead of every other account (priority 0 beats every positive
// rank) and silently promote it to the top of the rotation.
func (r *Repo) UpdateProviderConnection(id string, name string, priority *int, isActive bool, data string) error {
	activeInt := 0
	if isActive {
		activeInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var nameVal any
	if name != "" {
		nameVal = name
	}
	// The caller's payload is hydrated (the sealed credentials re-injected for
	// the edit), so it must be sealed again before it lands in `data` — the
	// same rule UpdateConnectionData follows (F-8dae05560e).
	sealed, err := r.sealOnWrite(id, data)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET name = ?, priority = ?, isActive = ?, data = ?, updatedAt = ?, disabledReason = CASE WHEN ? = 1 THEN '' ELSE disabledReason END, disabledAt = CASE WHEN ? = 1 THEN '' ELSE disabledAt END WHERE id = ?`,
		nameVal, priority, activeInt, sealed, now, activeInt, activeInt, id,
	)
	if err != nil {
		return fmt.Errorf("update provider connection %s: %w", id, err)
	}
	return nil
}

// UpdateConnectionData updates only the data payload and updatedAt.
// Background writers (token refresh, node sync, probe persist) must use this:
// a full-row update writes back the name/isActive/priority they read before the
// write, which reverts a reorder or a toggle the user just performed.
func (r *Repo) UpdateConnectionData(id string, data string) error {
	// Seal before the data write so a credential is never briefly readable in
	// `data` after this call returns. A payload with no whitelisted credential
	// (a background writer touching only expiresAt) is stored verbatim and the
	// existing sealed slots are left alone.
	sealed, err := r.sealOnWrite(id, data)
	if err != nil {
		return err
	}
	now := nowUTC()
	if _, err = r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?`,
		sealed, now, id,
	); err != nil {
		return fmt.Errorf("update connection data %s: %w", id, err)
	}
	return nil
}

// DeleteProviderConnection deletes a provider connection by its ID.
func (r *Repo) DeleteProviderConnection(id string) error {
	_, err := r.db.ExecContext(context.Background(), `DELETE FROM providerConnections WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete provider connection %s: %w", id, err)
	}
	return nil
}

// SetConnectionStatus updates the isActive status and updatedAt of a provider connection.
func (r *Repo) SetConnectionStatus(id string, isActive bool) error {
	activeInt := 0
	if isActive {
		activeInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET isActive = ?, updatedAt = ?, disabledReason = CASE WHEN ? = 1 THEN '' ELSE disabledReason END, disabledAt = CASE WHEN ? = 1 THEN '' ELSE disabledAt END WHERE id = ?`,
		activeInt, now, activeInt, activeInt, id,
	)
	if err != nil {
		return fmt.Errorf("set connection status %s: %w", id, err)
	}
	return nil
}

// SetConnectionPriority updates the priority and updatedAt of a provider connection.
func (r *Repo) SetConnectionPriority(id string, priority int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET priority = ?, updatedAt = ? WHERE id = ?`,
		priority, now, id,
	)
	if err != nil {
		return fmt.Errorf("set connection priority %s: %w", id, err)
	}
	return nil
}

// ReorderProviderConnections atomically moves one connection within its
// provider's pool and renumbers the whole pool to a contiguous 1..N sequence.
//
// The dashboard previously reordered with two independent full-row PUTs. That
// has no cross-row transaction, so a partial failure left two rows sharing a
// priority — and a stable sort over tied priorities then made every later swap
// a literal no-op, permanently bricking the pair. Doing the swap plus the
// renumber in one SQLite transaction makes partial failure impossible, and
// normalising to 1..N also repairs any duplicates left behind by older data.
// direction is -1 to move the row up and +1 to move it down.
func (r *Repo) ReorderProviderConnections(provider, id string, direction int) error {
	tx, err := r.db.BeginTx(context.Background(), nil)
	if err != nil {
		return fmt.Errorf("reorder %s/%s: begin transaction: %w", provider, id, err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(context.Background(),
		`SELECT id FROM providerConnections WHERE provider = ?
		 ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, updatedAt DESC, id ASC`,
		provider,
	)
	if err != nil {
		return fmt.Errorf("reorder %s/%s: read pool: %w", provider, id, err)
	}
	defer func() { _ = rows.Close() }()
	var order []string
	for rows.Next() {
		var rowID string
		if scanErr := rows.Scan(&rowID); scanErr != nil {
			return fmt.Errorf("reorder %s/%s: scan pool: %w", provider, id, scanErr)
		}
		order = append(order, rowID)
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("reorder %s/%s: read pool: %w", provider, id, err)
	}

	idx := slices.Index(order, id)
	if idx < 0 {
		return fmt.Errorf("reorder %s/%s: connection not found in provider pool", provider, id)
	}
	target := idx + direction
	// At the edge there is no swap: the renumbering below still runs, so a
	// pool carrying stale or duplicate priorities is normalised even on a
	// no-move request.
	if target >= 0 && target < len(order) {
		order[idx], order[target] = order[target], order[idx]
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for i, rowID := range order {
		if _, err = tx.ExecContext(context.Background(),
			`UPDATE providerConnections SET priority = ?, updatedAt = ? WHERE id = ?`,
			i+1, now, rowID,
		); err != nil {
			return fmt.Errorf("reorder %s/%s: write rank %d: %w", provider, id, i+1, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("reorder %s/%s: commit: %w", provider, id, err)
	}
	return nil
}

// comboVersionNow is the updatedAt token every combo write stamps. One format
// across create, CAS and the side writes: a second-precision stamp from one
// path compared against a nanosecond stamp from another never matches, so the
// optimistic lock would report a false conflict on the next save.
//
// The clock alone is not enough for uniqueness: the platform clock is coarse
// (Windows ticks can repeat across two quick writes), so two edits in one tick
// would format the identical token and a stale CAS would match. The last
// issued instant is kept and bumped by a nanosecond when the clock has not
// moved, which makes every token strictly greater than the previous one.
func comboVersionNow() string {
	comboVersionMu.Lock()
	defer comboVersionMu.Unlock()
	now := time.Now().UTC()
	if !now.After(comboVersionLast) {
		now = comboVersionLast.Add(time.Nanosecond)
	}
	comboVersionLast = now
	return now.Format(time.RFC3339Nano)
}

var (
	comboVersionMu   sync.Mutex
	comboVersionLast time.Time
)

// ErrComboNameExists reports a write that collides with another combo's UNIQUE
// name. Handlers map it to 409 instead of the generic 500 a raw constraint
// error would produce.
var ErrComboNameExists = errors.New("combo name already exists")

// comboWriteErr classifies a combo write error.
func comboWriteErr(op, id string, err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: combos.name") {
		return fmt.Errorf("%s combo %s: %w", op, id, ErrComboNameExists)
	}
	return fmt.Errorf("%s combo %s: %w", op, id, err)
}

// ComboMeta is the optional state that must land in the same transaction as
// the combo row: the N3 budget and the smart rule list. SetBudget/SetRules
// distinguish "clear" from "leave alone" — a zero budget with SetBudget false
// is not the same write as an explicit clear, and the rule column is only
// replaced when the caller sent a rule list.
type ComboMeta struct {
	BudgetLimitMicros int64
	BudgetPeriod      string
	SetBudget         bool
	Rules             string
	SetRules          bool
}

// CreateCombo inserts a new combo routing configuration.
//
// The strategy argument is accepted for API compatibility and deliberately
// ignored: the routing strategy is owned by settings.comboStrategies (see
// resolveComboStrategy), and the combos table has no column for it.
func (r *Repo) CreateCombo(id, name, kind, modelsJSON, strategy string) error {
	return r.CreateComboWithMeta(context.Background(), id, name, kind, modelsJSON, ComboMeta{})
}

// CreateComboWithMeta inserts a combo and its budget/rules in one transaction,
// so a rejected side write rolls the row back instead of leaving a half-created
// combo behind.
func (r *Repo) CreateComboWithMeta(ctx context.Context, id, name, kind, modelsJSON string, meta ComboMeta) error {
	if meta.SetBudget && !r.combosBudgetPresent() {
		return fmt.Errorf("create combo %s: budget columns missing (run the schema ensure pass)", id)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create combo %s: begin: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	now := comboVersionNow()
	var kindVal any
	if kind != "" {
		kindVal = kind
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?)`,
		id, name, kindVal, modelsJSON, now, now,
	); err != nil {
		return comboWriteErr("create", id, err)
	}
	if meta.SetBudget {
		if _, err := tx.ExecContext(ctx,
			`UPDATE combos SET budgetLimitMicros = ?, budgetPeriod = ? WHERE id = ?`,
			meta.BudgetLimitMicros, meta.BudgetPeriod, id,
		); err != nil {
			return fmt.Errorf("create combo %s: budget: %w", id, err)
		}
	}
	if meta.SetRules {
		if _, err := tx.ExecContext(ctx,
			`UPDATE combos SET `+rulesColumn+` = ? WHERE id = ?`, meta.Rules, id,
		); err != nil {
			return fmt.Errorf("create combo %s: rules: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create combo %s: commit: %w", id, err)
	}
	return nil
}

// UpdateCombo updates an existing combo routing configuration. The strategy
// argument is accepted for API compatibility and ignored, like CreateCombo.
func (r *Repo) UpdateCombo(id, name, kind, modelsJSON, strategy string) error {
	now := comboVersionNow()
	var kindVal any
	if kind != "" {
		kindVal = kind
	}
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE combos SET name = ?, kind = ?, models = ?, updatedAt = ? WHERE id = ?`,
		name, kindVal, modelsJSON, now, id,
	)
	if err != nil {
		return comboWriteErr("update", id, err)
	}
	return nil
}

// UpdateComboIfVersion is the compare-and-swap form of UpdateCombo behind the
// combo optimistic lock (A11), without the optional side writes.
func (r *Repo) UpdateComboIfVersion(ctx context.Context, id, expectedVersion, name, kind, modelsJSON, strategy string) (bool, error) {
	updated, _, err := r.UpdateComboIfVersionWithMeta(ctx, id, expectedVersion, name, kind, modelsJSON, ComboMeta{})
	return updated, err
}

// UpdateComboIfVersionWithMeta is the compare-and-swap update plus the optional
// budget/rules side writes, all inside one transaction. It only applies the
// edit when the row's current updatedAt still equals expectedVersion, so two
// concurrent editors cannot silently overwrite each other. An empty
// expectedVersion means the caller did not opt into optimistic locking.
//
// It returns the version token the row now carries (empty when nothing was
// updated), so the caller can hand it back to the client instead of re-reading
// the row. The CAS statement is the only writer of updatedAt: the side writes
// touch their own columns, so a successful save has exactly one new version and
// the next save with that version cannot spuriously 409.
func (r *Repo) UpdateComboIfVersionWithMeta(ctx context.Context, id, expectedVersion, name, kind, modelsJSON string, meta ComboMeta) (bool, string, error) {
	if meta.SetBudget && !r.combosBudgetPresent() {
		return false, "", fmt.Errorf("update combo %s: budget columns missing (run the schema ensure pass)", id)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", fmt.Errorf("update combo %s: begin: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	now := comboVersionNow()
	var kindVal any
	if kind != "" {
		kindVal = kind
	}
	var res sql.Result
	if expectedVersion == "" {
		res, err = tx.ExecContext(ctx,
			`UPDATE combos SET name = ?, kind = ?, models = ?, updatedAt = ? WHERE id = ?`,
			name, kindVal, modelsJSON, now, id,
		)
	} else {
		res, err = tx.ExecContext(ctx,
			`UPDATE combos SET name = ?, kind = ?, models = ?, updatedAt = ? WHERE id = ? AND updatedAt = ?`,
			name, kindVal, modelsJSON, now, id, expectedVersion,
		)
	}
	if err != nil {
		return false, "", comboWriteErr("update", id, err)
	}
	affected, raErr := res.RowsAffected()
	if raErr != nil {
		return false, "", fmt.Errorf("update combo %s: rows affected: %w", id, raErr)
	}
	if affected == 0 {
		return false, "", nil
	}
	if meta.SetBudget {
		if _, err := tx.ExecContext(ctx,
			`UPDATE combos SET budgetLimitMicros = ?, budgetPeriod = ? WHERE id = ?`,
			meta.BudgetLimitMicros, meta.BudgetPeriod, id,
		); err != nil {
			return false, "", fmt.Errorf("update combo %s: budget: %w", id, err)
		}
	}
	if meta.SetRules {
		if _, err := tx.ExecContext(ctx,
			`UPDATE combos SET `+rulesColumn+` = ? WHERE id = ?`, meta.Rules, id,
		); err != nil {
			return false, "", fmt.Errorf("update combo %s: rules: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, "", fmt.Errorf("update combo %s: commit: %w", id, err)
	}
	return true, now, nil
}
func (r *Repo) DeleteCombo(id string) error {
	_, err := r.db.ExecContext(context.Background(), `DELETE FROM combos WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete combo %s: %w", id, err)
	}
	return nil
}

// GetApiKeys retrieves all client API keys ordered by createdAt DESC.
//
// The read goes through the shared apiKeyColumns/apiKeyScan pair so a new
// governance column is added in exactly one place; a hand-copied SELECT here
// is how a column silently stops being returned to the dashboard.
func (r *Repo) GetApiKeys() ([]*models.APIKey, error) {
	// Pending per-key usage counters live in memory between flushes; drain
	// them so the dashboard shows the counts the requests actually made.
	if err := r.FlushApiKeyUsage(); err != nil {
		log.Warn("apikeys", "flush api key usage failed", "error", err)
	}
	rows, err := r.db.QueryContext(context.Background(), r.apiKeyColumnsFor()+` FROM apiKeys ORDER BY createdAt DESC`)
	if err != nil {
		return nil, fmt.Errorf("get api keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	level := r.apiKeySchema()
	keys := make([]*models.APIKey, 0)
	for rows.Next() {
		var k models.APIKey
		dest, apply := apiKeyScan(&k, level)
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		apply()
		keys = append(keys, &k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api keys: %w", err)
	}
	return keys, nil
}

// CreateApiKey inserts a new client API key with isActive set to 1. The caller
// supplies the secret in the clear, so this is the legacy/import path; issued
// keys go through CreateHashedApiKey instead.
func (r *Repo) CreateApiKey(id, key, name, machineID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	var nameVal, machineVal any
	if name != "" {
		nameVal = name
	}
	if machineID != "" {
		machineVal = machineID
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO apiKeys (id, key, name, machineId, isActive, createdAt) VALUES (?, ?, ?, ?, 1, ?)`,
		id, key, nameVal, machineVal, now,
	)
	if err != nil {
		return fmt.Errorf("create api key %s: %w", id, err)
	}
	return nil
}

// CreateHashedApiKey inserts a key whose secret exists only as an argon2id
// verifier. The `key` column holds the per-row sentinel the UNIQUE constraint
// needs, keyDisplay records the mask the usage ledger matches on, and one
// statement means a row is never observable with the secret in the clear.
func (r *Repo) CreateHashedApiKey(id, keyHash, lookupHash, keyDisplay, name, machineID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	var nameVal, machineVal any
	if name != "" {
		nameVal = name
	}
	if machineID != "" {
		machineVal = machineID
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO apiKeys (id, key, keyHash, lookupHash, keyDisplay, name, machineId, isActive, createdAt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		id, hashedKeySentinel(lookupHash), keyHash, lookupHash, keyDisplay, nameVal, machineVal, now,
	)
	if err != nil {
		return fmt.Errorf("create api key %s: %w", id, err)
	}
	return nil
}

// DeleteApiKey deletes a client API key by its ID.
func (r *Repo) DeleteApiKey(id string) error {
	_, err := r.db.ExecContext(context.Background(), `DELETE FROM apiKeys WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete api key %s: %w", id, err)
	}
	return nil
}

// SetApiKeyStatus updates the isActive status of a client API key.
func (r *Repo) SetApiKeyStatus(id string, isActive bool) error {
	activeInt := 0
	if isActive {
		activeInt = 1
	}
	_, err := r.db.ExecContext(context.Background(), `UPDATE apiKeys SET isActive = ? WHERE id = ?`, activeInt, id)
	if err != nil {
		return fmt.Errorf("set api key status %s: %w", id, err)
	}
	return nil
}

// UpdateApiKeyUsage increments usedCount and sets lastUsedAt.
func (r *Repo) UpdateApiKeyUsage(keyID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET lastUsedAt = ?, usedCount = usedCount + 1 WHERE id = ?`,
		now, keyID,
	)
	if err != nil {
		return fmt.Errorf("update api key usage %s: %w", keyID, err)
	}
	return nil
}

// SetApiKeyRateLimit updates rate limit columns for an API key.
func (r *Repo) SetApiKeyRateLimit(keyID string, rpm, tpm, concurrency int) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET rateLimitRPM = ?, rateLimitTPM = ?, rateLimitConcurrency = ? WHERE id = ?`,
		rpm, tpm, concurrency, keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key rate limit %s: %w", keyID, err)
	}
	return nil
}

// SetApiKeyBudget updates the cumulative token quota and the concurrency-queue
// timeout for an API key (F-1b).
//
// Both are whole non-negative counts where 0 means "unset": a quota of 0 is
// unlimited and a queue timeout of 0 falls back to the server default, exactly
// as the dashboard's own columns read them.
func (r *Repo) SetApiKeyBudget(keyID string, tokenQuota, queueTimeoutMs int) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET tokenQuota = ?, queueTimeoutMs = ? WHERE id = ?`,
		tokenQuota, queueTimeoutMs, keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key budget %s: %w", keyID, err)
	}
	return nil
}

// SetApiKeyPeriodBudget updates the per-period spend ceiling for an API key
// (F-2): the cost and token limits, the window they are measured over, the
// alert percentage and whether the ceiling refuses with 402 when reached.
//
// 0 and "" mean "not set" on every column, which leaves the key's plan (or no
// budget) in charge — the same convention rateLimitRPM uses, so a dashboard
// dialog that blanks a field disables that axis rather than setting it to zero.
func (r *Repo) SetApiKeyPeriodBudget(keyID string, limitMicros, limitTokens int64, period string, alertPct int, hardCutoff bool) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET limitMicros = ?, limitTokens = ?, budgetPeriod = ?, alertPct = ?, hardCutoff = ? WHERE id = ?`,
		limitMicros, limitTokens, period, alertPct, boolToInt(hardCutoff), keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key period budget %s: %w", keyID, err)
	}
	return nil
}

// GetApiKeyTokenUsage returns the cumulative prompt+completion tokens a key has
// spent since its budget was last reset, which is what tokenQuota is measured
// against. A key that has never been reset spends against its whole life, the
// pre-#365 answer; see ResetApiKeyQuota for why the reset is a baseline stamp
// rather than a counter.
//
// Matching is by the raw key's masked form, because that is what this gateway
// writes into usageHistory (maskAPIKey). The stored value is not uniform across
// a shared database: rows the upstream Next.js dashboard wrote keep the full
// key, so both spellings are matched. A missing or empty history is 0 tokens
// spent, not an error — a fresh key has simply spent nothing.
func (r *Repo) GetApiKeyTokenUsage(rawKey string) (int, error) {
	// The limiter's reader interface predates context, and this method is the
	// one it calls, so the lookup runs on the background context rather than
	// widening a shipped interface from under the middleware package.
	ctx := context.Background()
	mark, err := r.quotaResetIDForKey(ctx, rawKey)
	if err != nil {
		return 0, err
	}
	return r.tokenUsageSince(ctx, "", rawKey, mark)
}

// SetApiKeyExpiry sets expiresAt for an API key.
func (r *Repo) SetApiKeyExpiry(keyID, expiresAt string) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET expiresAt = ? WHERE id = ?`,
		expiresAt, keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key expiry %s: %w", keyID, err)
	}
	return nil
}

// SetApiKeyMetadata sets metadata JSON for an API key.
func (r *Repo) SetApiKeyMetadata(keyID, metadata string) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET metadata = ? WHERE id = ?`,
		metadata, keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key metadata %s: %w", keyID, err)
	}
	return nil
}

// SetApiKeyName renames an API key. The name is operator-facing only — it never
// reaches the wire — so an empty value clears it and the UI falls back to the
// masked display.
func (r *Repo) SetApiKeyName(keyID, name string) error {
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET name = ? WHERE id = ?`,
		name, keyID,
	)
	if err != nil {
		return fmt.Errorf("set api key name %s: %w", keyID, err)
	}
	return nil
}

// GetKVScope retrieves all key-value pairs for a given scope.
func (r *Repo) GetKVScope(scope string) (map[string]string, error) {
	rows, err := r.db.QueryContext(context.Background(), `SELECT key, value FROM kv WHERE scope = ?`, scope)
	if err != nil {
		return nil, fmt.Errorf("get kv scope %s: %w", scope, err)
	}
	defer func() { _ = rows.Close() }()

	result := make(map[string]string)
	for rows.Next() {
		var key, val string
		if err := rows.Scan(&key, &val); err != nil {
			return nil, fmt.Errorf("scan kv scope %s: %w", scope, err)
		}
		result[key] = val
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate kv scope %s: %w", scope, err)
	}
	return result, nil
}

// SetKV inserts or updates a key-value pair for a given scope.
func (r *Repo) SetKV(scope, key, value string) error {
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO kv (scope, key, value) VALUES (?, ?, ?) ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`,
		scope, key, value,
	)
	if err != nil {
		return fmt.Errorf("set kv [%s] %s: %w", scope, key, err)
	}
	return nil
}

// MutateKV applies mutate to one key's stored value in a transaction. A plain
// read-then-SetKV loses the other writer's entries when two requests merge into
// the same JSON blob (two auto-disable runs each adding a model id). An empty
// old value means the key does not exist yet; returning ErrNoChange skips the
// write. Under contention mutate may run more than once, so it must be
// idempotent.
func (r *Repo) MutateKV(scope, key string, mutate func(old string) (string, error)) error {
	var err error
	for attempt := 1; attempt <= mutateAttempts; attempt++ {
		err = r.mutateKVOnce(scope, key, mutate)
		if err == nil || !isSQLiteBusy(err) {
			return err
		}
		time.Sleep(time.Duration(attempt) * 5 * time.Millisecond)
	}
	return err
}

func (r *Repo) mutateKVOnce(scope, key string, mutate func(old string) (string, error)) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("mutate kv [%s] %s: nil repo", scope, key)
	}
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("mutate kv [%s] %s: %w", scope, key, err)
	}
	defer func() { _ = tx.Rollback() }()

	var old string
	err = tx.QueryRowContext(ctx, `SELECT value FROM kv WHERE scope = ? AND key = ?`, scope, key).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("mutate kv [%s] %s: %w", scope, key, err)
	}
	next, err := mutate(old)
	if err != nil {
		if errors.Is(err, ErrNoChange) {
			return nil
		}
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO kv (scope, key, value) VALUES (?, ?, ?) ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`,
		scope, key, next,
	); err != nil {
		return fmt.Errorf("mutate kv [%s] %s: %w", scope, key, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("mutate kv [%s] %s: commit: %w", scope, key, err)
	}
	return nil
}

// KVEntry is one key-value pair written by SetKVMany.
type KVEntry struct {
	Key   string
	Value string
}

// SetKVMany writes every entry of one scope in a single transaction.
//
// The bulk custom-model save is one request by design
// (docs/provider-limits-plan.md D9), and a response that reports "8 added" must
// not leave three of them written because the process stopped halfway: either the
// batch lands or none of it does. The per-line reasons in that response explain
// the lines the caller dropped before the write, which is where a genuinely
// rejected line belongs — not in a half-applied table.
func (r *Repo) SetKVMany(ctx context.Context, scope string, entries []KVEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set kv batch [%s]: %w", scope, err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, entry := range entries {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO kv (scope, key, value) VALUES (?, ?, ?) ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`,
			scope, entry.Key, entry.Value,
		); err != nil {
			return fmt.Errorf("set kv batch [%s] %s: %w", scope, entry.Key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("set kv batch [%s]: %w", scope, err)
	}
	return nil
}

// DeleteKV removes a key-value pair for a given scope.
func (r *Repo) DeleteKV(scope, key string) error {
	_, err := r.db.ExecContext(context.Background(), `DELETE FROM kv WHERE scope = ? AND key = ?`, scope, key)
	if err != nil {
		return fmt.Errorf("delete kv [%s] %s: %w", scope, key, err)
	}
	return nil
}

// GetSettingsRaw reads settings row id=1 data JSON into map[string]any.
// Returns an empty map if no settings row exists.
func (r *Repo) GetSettingsRaw() (map[string]any, error) {
	var rawData string
	err := r.db.QueryRowContext(context.Background(), `SELECT data FROM settings WHERE id = 1`).Scan(&rawData)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return make(map[string]any), nil
		}
		return nil, fmt.Errorf("get settings raw: %w", err)
	}
	if rawData == "" {
		return make(map[string]any), nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil {
		return nil, fmt.Errorf("unmarshal settings data: %w", err)
	}
	if raw == nil {
		raw = make(map[string]any)
	}
	return raw, nil
}

// UpdateSettingsRaw reads settings row id=1 data JSON into map[string]any,
// merges updates into it, re-marshals, and updates settings row id=1.
//
// The merge runs under the settings write lock, and a row that cannot be read
// is not replaced: writing back only the updates would drop every other
// setting the operator had set.
func (r *Repo) UpdateSettingsRaw(updates map[string]any) error {
	return r.updateSettings(func(existing map[string]any) error {
		for k, v := range updates {
			existing[k] = v
		}
		return nil
	})
}
