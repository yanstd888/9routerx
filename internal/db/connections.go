// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
)

// providerConnectionColumns is the single column list every connection read
// selects, so a schema addition lands in one place instead of three literals
// that have to stay in step by hand.
const providerConnectionColumns = `id, provider, authType, name, email, priority, isActive, data, lastUsedAt, consecutiveUseCount, createdAt, updatedAt, disabledReason, disabledAt`

// connectionSortOrder mirrors the JavaScript ordering: rows with no priority sort
// last, ties break on the most recently updated row.
const connectionSortOrder = `ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, updatedAt DESC`

// ErrNoChange tells MutateConnectionData to drop its transaction without
// writing: the callback returns it when the payload already holds the value.
var ErrNoChange = errors.New("no change")

// scanConnection fills a connection from a row shaped like
// providerConnectionColumns. Both *sql.Row and *sql.Rows satisfy it, so the
// single-row and list readers cannot drift apart in column order.
func scanConnection(scan func(dest ...any) error, conn *models.ProviderConnection, sealed *[6]sql.NullString) error {
	fields := []any{
		&conn.ID, &conn.Provider, &conn.AuthType, &conn.Name, &conn.Email,
		&conn.Priority, &conn.IsActive, &conn.Data, &conn.LastUsedAt, &conn.ConsecutiveUseCount,
		&conn.CreatedAt, &conn.UpdatedAt,
		&conn.DisabledReason, &conn.DisabledAt,
	}
	if sealed != nil {
		for i := range sealed {
			fields = append(fields, &sealed[i])
		}
	}
	return scan(fields...)
}

// createProviderConnectionTx inserts one connection and seals its payload in
// the same transaction, so a row never commits with a plaintext credential or
// exists at all if sealing fails.
func (r *Repo) createProviderConnectionTx(id, query string, args []any, dataJSON string) error {
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create provider connection: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("create provider connection: %w", err)
	}
	sealed, err := r.sealConnectionDataOn(tx, id, dataJSON)
	if err != nil {
		return err
	}
	if sealed != dataJSON {
		if _, err := tx.ExecContext(ctx, `UPDATE providerConnections SET data = ? WHERE id = ?`, sealed, id); err != nil {
			return fmt.Errorf("create provider connection: redact data: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create provider connection: commit: %w", err)
	}
	return nil
}

// CreateProviderConnection inserts a new provider connection carrying just an
// API key, the shape OAuth imports and CLI provisioning use.
func (r *Repo) CreateProviderConnection(id, provider, authType, name string, apiKey string) error {
	data, err := json.Marshal(map[string]string{"apiKey": apiKey})
	if err != nil {
		return fmt.Errorf("marshal provider connection data: %w", err)
	}
	now := nowUTC()
	return r.createProviderConnectionTx(id,
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, 1, ?, ?, ?)`,
		[]any{id, provider, authType, name, string(data), now, now},
		string(data),
	)
}

// CreateProviderConnectionFull inserts a provider connection with an explicit
// priority and a full data payload (apiKey + providerSpecificData + testStatus
// + proxyPoolId, as the dashboard add-key modal sends them). A nil priority
// falls back to max(existing priority for the provider) + 1, matching upstream
// connectionsRepo when the caller omits priority.
func (r *Repo) CreateProviderConnectionFull(id, provider, authType, name string, priority *int, dataJSON string) error {
	if dataJSON == "" {
		dataJSON = "{}"
	}
	priorityVal := 1
	if priority != nil {
		priorityVal = *priority
	} else if next, err := r.NextConnectionPriority(provider); err == nil && next > 0 {
		priorityVal = next
	}
	now := nowUTC()
	return r.createProviderConnectionTx(id,
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		[]any{id, provider, authType, name, priorityVal, dataJSON, now, now},
		dataJSON,
	)
}

// ResolveDefaultPriority returns the next sequential priority for a provider
// (max(existing priority) + 1), or 1 if no connections exist yet.
func (r *Repo) ResolveDefaultPriority(provider string) int {
	if r == nil || r.db == nil {
		return 1
	}
	if next, err := r.NextConnectionPriority(provider); err == nil && next > 0 {
		return next
	}
	return 1
}

// UpsertProviderConnectionFull inserts or updates one connection atomically.
//
// The old callers read the row, then INSERTed or UPDATEd: two concurrent logins
// for the same account both read "no row", both inserted, and one got a UNIQUE
// violation while its token was already spent. ON CONFLICT(id) makes the second
// writer an update instead. The credential fields are sealed inside the same
// transaction, so the row never commits with a plaintext secret in `data`, and
// a stored refresh token survives a payload that omits it.
func (r *Repo) UpsertProviderConnectionFull(id, provider, authType, name string, priority *int, dataJSON string) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("upsert provider connection %s: nil repo", id)
	}
	if dataJSON == "" {
		dataJSON = "{}"
	}
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upsert provider connection %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	var priorityArg any
	if priority != nil {
		priorityArg = *priority
	}

	// The priority for a new row is resolved inside the INSERT: a separate
	// SELECT first would open a read snapshot, and upgrading it to a write
	// after another connection committed fails with SQLITE_BUSY instead of
	// waiting. One statement never needs an upgrade.
	now := nowUTC()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		VALUES (?, ?, ?, ?, COALESCE(?, (SELECT MAX(priority) + 1 FROM providerConnections WHERE provider = ?), 1), 1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = CASE WHEN excluded.name = '' THEN providerConnections.name ELSE excluded.name END,
			data = CASE
				WHEN json_extract(excluded.data, '$.refreshToken') IS NULL
				 AND json_extract(providerConnections.data, '$.refreshToken') IS NOT NULL
				THEN json_set(excluded.data, '$.refreshToken', json_extract(providerConnections.data, '$.refreshToken'))
				ELSE excluded.data
			END,
			updatedAt = excluded.updatedAt`,
		id, provider, authType, name, priorityArg, provider, dataJSON, now, now,
	); err != nil {
		return fmt.Errorf("upsert provider connection %s: %w", id, err)
	}
	// Seal the payload as stored, not the input: the ON CONFLICT above keeps a
	// stored refresh token the incoming payload omitted, and sealing the input
	// would then redact that merged token away.
	var merged string
	if err := tx.QueryRowContext(ctx, `SELECT data FROM providerConnections WHERE id = ?`, id).Scan(&merged); err != nil {
		return fmt.Errorf("upsert provider connection %s: read merged data: %w", id, err)
	}
	sealed, err := r.sealConnectionDataOn(tx, id, merged)
	if err != nil {
		return err
	}
	if sealed != merged {
		if _, err := tx.ExecContext(ctx,
			`UPDATE providerConnections SET data = ? WHERE id = ?`, sealed, id,
		); err != nil {
			return fmt.Errorf("upsert provider connection %s: redact data: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert provider connection %s: commit: %w", id, err)
	}
	return nil
}

// mutateAttempts bounds the retry loop in MutateConnectionData and MutateKV. A
// transaction that read before another writer committed cannot upgrade to a
// write and gets SQLITE_BUSY immediately (the busy handler cannot help), so
// retrying the whole transaction is the only driver-agnostic fix.
const mutateAttempts = 5

// MutateConnectionData applies mutate to a connection's data payload in one
// transaction. The callback sees the opened payload (sealed credentials
// re-injected) and edits it in place; the result is re-sealed and stored before
// commit. A caller-side read-modify-write loses the other writer's fields when
// two writers interleave (a refresh rotation dropping another's new refresh
// token), while field-level SQL cannot express every merge the callbacks do.
//
// Under contention the callback may run more than once, so it must be
// idempotent; it must not have side effects outside the map it edits.
func (r *Repo) MutateConnectionData(id string, mutate func(fields map[string]any) error) error {
	var err error
	for attempt := 1; attempt <= mutateAttempts; attempt++ {
		err = r.mutateConnectionDataOnce(id, mutate)
		if err == nil || !isSQLiteBusy(err) {
			return err
		}
		time.Sleep(time.Duration(attempt) * 5 * time.Millisecond)
	}
	return err
}

// isSQLiteBusy matches the driver's busy/locked errors by message so the repo
// layer does not take a dependency on the sqlite driver package.
func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

func (r *Repo) mutateConnectionDataOnce(id string, mutate func(fields map[string]any) error) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("mutate connection data %s: nil repo", id)
	}
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("mutate connection data %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	var raw string
	if err := tx.QueryRowContext(ctx,
		`SELECT data FROM providerConnections WHERE id = ? LIMIT 1`, id,
	).Scan(&raw); err != nil {
		return fmt.Errorf("mutate connection data %s: %w", id, err)
	}
	fields, ok := decodeObject(raw)
	if !ok {
		fields = map[string]any{}
	}
	if r.sealingEnabled() {
		if opened, ok := decodeObject(r.openConnectionData(id, raw, readSealedPair(tx, id))); ok {
			fields = opened
		}
	}
	if err := mutate(fields); err != nil {
		if errors.Is(err, ErrNoChange) {
			return nil
		}
		return err
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("mutate connection data %s: marshal: %w", id, err)
	}
	sealed, err := r.sealConnectionDataOn(tx, id, string(encoded))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?`, sealed, nowUTC(), id,
	); err != nil {
		return fmt.Errorf("mutate connection data %s: write: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("mutate connection data %s: commit: %w", id, err)
	}
	return nil
}

// NextConnectionPriority returns max(priority) + 1 for a provider, or 1 when the
// provider has no connections yet.
func (r *Repo) NextConnectionPriority(provider string) (int, error) {
	var maxPriority sql.NullInt64
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT MAX(priority) FROM providerConnections WHERE provider = ?`, provider,
	).Scan(&maxPriority); err != nil {
		return 0, fmt.Errorf("next connection priority for %s: %w", provider, err)
	}
	if !maxPriority.Valid {
		return 1, nil
	}
	return int(maxPriority.Int64) + 1, nil
}

// GetProviderConnectionByName returns the apikey connection carrying this
// (provider, authType, name), or nil when the name is free. Apikey connections
// are the ones deduped by name: oauth and access_token rows are identified by
// their account, and the user manages their duplicates by hand.
func (r *Repo) GetProviderConnectionByName(provider, authType, name string) (*models.ProviderConnection, error) {
	if name == "" {
		return nil, nil
	}
	var conn models.ProviderConnection
	row := r.db.QueryRowContext(context.Background(),
		`SELECT `+providerConnectionColumns+` FROM providerConnections
		 WHERE provider = ? AND authType = ? AND name = ? LIMIT 1`,
		provider, authType, name,
	)
	err := scanConnection(row.Scan, &conn, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get provider connection by name for %s: %w", provider, err)
	}
	if err := r.hydrate(&conn); err != nil {
		return nil, err
	}
	return &conn, nil
}

// GetProviderConnectionByID retrieves a single provider connection by primary
// key. Returns nil, nil when no row matches.
func (r *Repo) GetProviderConnectionByID(id string) (*models.ProviderConnection, error) {
	return r.GetProviderConnectionByIDContext(context.Background(), id)
}

// GetProviderConnectionByIDContext is the deadline-aware variant of
// GetProviderConnectionByID.
func (r *Repo) GetProviderConnectionByIDContext(ctx context.Context, id string) (*models.ProviderConnection, error) {
	var conn models.ProviderConnection
	err := scanConnection(r.db.QueryRowContext(ctx,
		`SELECT `+providerConnectionColumns+` FROM providerConnections WHERE id = ? LIMIT 1`,
		id,
	).Scan, &conn, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := r.hydrateContext(ctx, &conn); err != nil {
		return nil, err
	}
	return &conn, nil
}

// GetProviderConnectionsByIDs batch-loads provider connections by their IDs
// in a single query, eliminating the per-item SELECT calls that dominated
// import time for large bundles. Returns a map keyed by connection ID.
// Missing IDs are simply absent from the map — not an error.
func (r *Repo) GetProviderConnectionsByIDs(ids []string) (map[string]*models.ProviderConnection, error) {
	if len(ids) == 0 {
		return map[string]*models.ProviderConnection{}, nil
	}
	out := make(map[string]*models.ProviderConnection, len(ids))
	sealed := r.sealingEnabled()
	for _, chunk := range chunkIDs(ids) {
		got, sealedNow, err := r.getProviderConnectionsByIDsChunk(chunk, sealed)
		sealed = sealedNow
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

// getProviderConnectionsByIDsChunk runs one bounded IN query and reports the
// sealing state that served it: a schema without the vault columns downgrades
// to unsealed and stays downgraded for the remaining chunks.
func (r *Repo) getProviderConnectionsByIDsChunk(ids []string, sealed bool) (map[string]*models.ProviderConnection, bool, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	columns := providerConnectionColumns
	if sealed {
		columns += ", " + sealedColumns
	}
	//#nosec G202 -- only fixed "?" placeholders are concatenated; ids are bound args
	query := `SELECT ` + columns + ` FROM providerConnections WHERE id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
	rows, err := r.db.QueryContext(context.Background(), query, args...)
	if err != nil && sealed && r.missingVaultColumns(context.Background()) {
		sealed = false
		columns = providerConnectionColumns
		//#nosec G202 -- only fixed "?" placeholders are concatenated; ids are bound args
		query = `SELECT ` + columns + ` FROM providerConnections WHERE id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		rows, err = r.db.QueryContext(context.Background(), query, args...)
	}
	if err != nil {
		return nil, sealed, fmt.Errorf("list provider connections by ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var slots *[6]sql.NullString
	if sealed {
		slots = new([6]sql.NullString)
	}
	out := make(map[string]*models.ProviderConnection, len(ids))
	for rows.Next() {
		var conn models.ProviderConnection
		if err := scanConnection(rows.Scan, &conn, slots); err != nil {
			return nil, sealed, fmt.Errorf("scan provider connection: %w", err)
		}
		if slots != nil {
			conn.Data = r.openListedConnection(&conn, slots)
		}
		out[conn.ID] = &conn
	}
	if err := rows.Err(); err != nil {
		return nil, sealed, fmt.Errorf("iterate provider connections: %w", err)
	}
	return out, sealed, nil
}

// ReplaceProviderConnectionPayload rewrites an existing connection's name and
// data in place, keeping its id and position in the rotation. This is what an
// explicit overwrite does: the caller asked to change the key behind a name
// they already own, not to add a second row with the same name.
func (r *Repo) ReplaceProviderConnectionPayload(id, name, dataJSON string) error {
	// Seal first: this is the dashboard's overwrite path, so the new key must
	// never land in `data` in the clear even for the moment between the two
	// statements.
	sealed, err := r.sealOnWrite(id, dataJSON)
	if err != nil {
		return err
	}
	now := nowUTC()
	res, err := r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET name = ?, data = ?, updatedAt = ? WHERE id = ?`,
		name, sealed, now, id,
	)
	if err != nil {
		return fmt.Errorf("replace provider connection %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("replace provider connection %s: no such connection", id)
	}
	return nil
}

// ReplaceProviderConnectionPayloadFromBundle is the bundle-import variant of
// ReplaceProviderConnectionPayload. The bundle decides the endpoint and may
// deliberately omit credentials, so a sealed slot the payload does not name is
// cleared instead of being re-injected into the bundle's baseUrl on the next
// read. It also applies the bundle's provider and authType: authType selects
// the credential field the executor reads, so keeping the old one would pair
// the new payload with the wrong secret.
func (r *Repo) ReplaceProviderConnectionPayloadFromBundle(id, provider, authType, name, dataJSON string) error {
	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replace provider connection %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	sealed, err := r.sealConnectionDataOn(tx, id, dataJSON)
	if err != nil {
		return err
	}
	if r.sealingEnabled() {
		fields, ok := decodeObject(dataJSON)
		if !ok {
			fields = map[string]any{}
		}
		for _, slot := range SealedSlots {
			if payloadNamesSlot(fields, slot) {
				continue
			}
			if err := r.SetConnectionSealedTx(tx, id, slot, "", ""); err != nil {
				return err
			}
		}
	}
	now := nowUTC()
	res, err := tx.ExecContext(ctx,
		`UPDATE providerConnections SET provider = ?, authType = ?, name = ?, data = ?, updatedAt = ? WHERE id = ?`,
		provider, authType, name, sealed, now, id,
	)
	if err != nil {
		return fmt.Errorf("replace provider connection %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("replace provider connection %s: no such connection", id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("replace provider connection %s: commit: %w", id, err)
	}
	return nil
}

// GetConnectedProviders returns the set of provider ids that have at least one
// connection row. Used to seed the auto free-tier combo with models that are
// actually reachable from the user's configured providers.
func (r *Repo) GetConnectedProviders(ctx context.Context) (map[string]struct{}, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT DISTINCT provider FROM providerConnections")
	if err != nil {
		return nil, fmt.Errorf("get connected providers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]struct{})
	for rows.Next() {
		var provider string
		if err := rows.Scan(&provider); err != nil {
			return nil, fmt.Errorf("get connected providers: scan: %w", err)
		}
		if provider != "" {
			out[provider] = struct{}{}
		}
	}
	return out, rows.Err()
}

// GetProviderConnections retrieves provider connections. If activeOnly is true, only returns active ones.
func (r *Repo) GetProviderConnections(provider string, activeOnly bool) ([]*models.ProviderConnection, error) {
	return r.GetProviderConnectionsContext(context.Background(), provider, activeOnly)
}

// GetProviderConnectionsContext is the deadline-aware variant of
// GetProviderConnections.
func (r *Repo) GetProviderConnectionsContext(ctx context.Context, provider string, activeOnly bool) ([]*models.ProviderConnection, error) {
	if provider == "" {
		return r.ListProviderConnections(ctx, nil, activeOnly)
	}
	return r.ListProviderConnections(ctx, []string{provider}, activeOnly)
}

func providerConnectionListQuery(count int, activeOnly, sealed bool) string {
	columns := providerConnectionColumns
	if sealed {
		columns += ", " + sealedColumns
	}
	query := "SELECT " + columns + " FROM providerConnections "
	var filters []string
	if count > 0 {
		filters = append(filters, "provider IN (?"+strings.Repeat(",?", count-1)+")")
	}
	if activeOnly {
		filters = append(filters, "isActive = 1")
	}
	if len(filters) > 0 {
		query += "WHERE " + strings.Join(filters, " AND ") + " "
	}
	return query + connectionSortOrder
}

// ListProviderConnections reads all providers when ids is empty. Include the
// vault columns in the same snapshot so hydration never checks out a second
// database connection while the list cursor is open.
func (r *Repo) ListProviderConnections(ctx context.Context, ids []string, activeOnly bool) ([]*models.ProviderConnection, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	sealed := r.sealingEnabled()
	rows, err := r.db.QueryContext(ctx, providerConnectionListQuery(len(ids), activeOnly, sealed), args...)
	if err != nil && sealed && r.missingVaultColumns(ctx) {
		// Older schemas without vault columns previously returned the base rows.
		sealed = false
		rows, err = r.db.QueryContext(ctx, providerConnectionListQuery(len(ids), activeOnly, false), args...)
	}
	if err != nil {
		return nil, fmt.Errorf("list provider connections: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var slots *[6]sql.NullString
	if sealed {
		slots = new([6]sql.NullString)
	}
	var connections []*models.ProviderConnection
	for rows.Next() {
		var conn models.ProviderConnection
		if err := scanConnection(rows.Scan, &conn, slots); err != nil {
			return nil, fmt.Errorf("scan provider connection: %w", err)
		}
		if slots != nil {
			conn.Data = r.openListedConnection(&conn, slots)
		}
		connections = append(connections, &conn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate provider connections: %w", err)
	}
	return connections, nil
}

// Only retry a failed vault query on an old schema. A transient read error
// must never make a sealed row look like it has no credential.
func (r *Repo) missingVaultColumns(ctx context.Context) bool {
	var count int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('providerConnections')
		WHERE instr(', ' || ? || ', ', ', ' || name || ', ') > 0`, sealedColumns).Scan(&count)
	return err == nil && count < 2*len(SealedSlots)
}

// Match sealedPairFor on legacy rows. A NULL makes the whole tuple unusable.
func (r *Repo) openListedConnection(conn *models.ProviderConnection, slots *[6]sql.NullString) string {
	var sealed [6]string
	for i, slot := range slots {
		if !slot.Valid {
			// Consistent with the single-row reader: a NULL slot degrades
			// to plaintext, but never silently — log with the conn id.
			log.Warn("vault", "sealed slot NULL; row read as plaintext", "conn", conn.ID, "provider", conn.Provider)
			return conn.Data
		}
		sealed[i] = slot.String
	}
	return r.openConnectionData(conn.ID, conn.Data, sealed)
}

// MarkConnectionDisabledReason stamps why a connection is out of the active
// pool (the credential-failure auto-prune path) and deactivates it.
func (r *Repo) MarkConnectionDisabledReason(connID, reason string, now time.Time) error {
	if r == nil || r.db == nil || connID == "" {
		return fmt.Errorf("connections: mark disabled: nil repo or empty id")
	}
	_, err := r.db.ExecContext(context.Background(),
		`UPDATE providerConnections
		 SET disabledReason = ?, disabledAt = ?, isActive = 0
		 WHERE id = ?`,
		reason, now.UTC().Format(time.RFC3339), connID) //nolint:noctx
	if err != nil {
		return fmt.Errorf("connections: mark disabled %s: %w", connID, err)
	}
	return nil
}

// GetConnectionsDisabledBefore lists connection ids deactivated for a
// credential failure earlier than the cutoff — the auto-prune sweep's input.
func (r *Repo) GetConnectionsDisabledBefore(cutoff time.Time) ([]string, error) {
	rows, err := r.db.QueryContext(context.Background(),
		`SELECT id FROM providerConnections
		 WHERE isActive = 0 AND disabledReason != '' AND disabledAt != ''
		 AND disabledAt <= ?`,
		cutoff.UTC().Format(time.RFC3339)) //nolint:noctx
	if err != nil {
		return nil, fmt.Errorf("connections: disabled before %s: %w", cutoff.UTC().Format(time.RFC3339), err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("connections: disabled before: scan: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteConnectionDisabledBefore prunes one connection only if it is still
// deactivated for a credential failure at or before the cutoff. Re-checking the
// conditions in the DELETE keeps a connection the operator re-enabled between
// the sweep's read and this call.
func (r *Repo) DeleteConnectionDisabledBefore(connID string, cutoff time.Time) (bool, error) {
	if r == nil || r.db == nil || connID == "" {
		return false, fmt.Errorf("connections: prune disabled: nil repo or empty id")
	}
	res, err := r.db.ExecContext(context.Background(),
		`DELETE FROM providerConnections
		 WHERE id = ? AND isActive = 0 AND disabledReason != '' AND disabledAt != ''
		 AND disabledAt <= ?`,
		connID, cutoff.UTC().Format(time.RFC3339)) //nolint:noctx
	if err != nil {
		return false, fmt.Errorf("connections: prune disabled %s: %w", connID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("connections: prune disabled %s: rows affected: %w", connID, err)
	}
	return n > 0, nil
}
