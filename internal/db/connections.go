// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/models"
)

// providerConnectionColumns is the single column list every connection read
// selects, so a schema addition lands in one place instead of three literals
// that have to stay in step by hand.
const providerConnectionColumns = `id, provider, authType, name, email, priority, isActive, data, lastUsedAt, consecutiveUseCount, createdAt, updatedAt, disabledReason, disabledAt`

// connectionSortOrder mirrors the JavaScript ordering: rows with no priority sort
// last, ties break on the most recently updated row.
const connectionSortOrder = `ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, updatedAt DESC`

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

// CreateProviderConnection inserts a new provider connection carrying just an
// API key, the shape OAuth imports and CLI provisioning use.
func (r *Repo) CreateProviderConnection(id, provider, authType, name string, apiKey string) error {
	data, err := json.Marshal(map[string]string{"apiKey": apiKey})
	if err != nil {
		return fmt.Errorf("marshal provider connection data: %w", err)
	}
	now := nowUTC()
	if _, err = r.db.ExecContext(context.Background(),
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, 1, ?, ?, ?)`,
		id, provider, authType, name, string(data), now, now,
	); err != nil {
		return fmt.Errorf("create provider connection: %w", err)
	}
	// Seal after the insert: the sealed columns are written with one UPDATE per
	// slot, which needs the row to exist.
	sealed, err := r.sealOnWrite(id, string(data))
	if err != nil {
		return err
	}
	if sealed != string(data) {
		if _, err = r.db.ExecContext(context.Background(), `UPDATE providerConnections SET data = ? WHERE id = ?`, sealed, id); err != nil {
			return fmt.Errorf("create provider connection: redact data: %w", err)
		}
	}
	return nil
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
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		id, provider, authType, name, priorityVal, dataJSON, now, now,
	)
	if err != nil {
		return fmt.Errorf("create provider connection: %w", err)
	}
	// Seal after the insert so the credentials land in their own columns and
	// the stored payload keeps only what the model resolver must read.
	sealed, err := r.sealOnWrite(id, dataJSON)
	if err != nil {
		return err
	}
	if sealed == dataJSON {
		return nil
	}
	if _, err = r.db.ExecContext(context.Background(), `UPDATE providerConnections SET data = ? WHERE id = ?`, sealed, id); err != nil {
		return fmt.Errorf("create provider connection: redact data: %w", err)
	}
	return nil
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
	r.hydrate(&conn)
	return &conn, nil
}

// GetProviderConnectionByID retrieves a single provider connection by primary
// key. Returns nil, nil when no row matches.
func (r *Repo) GetProviderConnectionByID(id string) (*models.ProviderConnection, error) {
	var conn models.ProviderConnection
	err := scanConnection(r.db.QueryRowContext(context.Background(),
		`SELECT `+providerConnectionColumns+` FROM providerConnections WHERE id = ? LIMIT 1`,
		id,
	).Scan, &conn, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.hydrate(&conn)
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
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	sealed := r.sealingEnabled()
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
		return nil, fmt.Errorf("list provider connections by ids: %w", err)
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
			return nil, fmt.Errorf("scan provider connection: %w", err)
		}
		if slots != nil {
			conn.Data = r.openListedConnection(&conn, slots)
		}
		out[conn.ID] = &conn
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate provider connections: %w", err)
	}
	return out, nil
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
	sealed, err := r.sealOnWrite(id, dataJSON)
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
			if err := r.SetConnectionSealed(id, slot, "", ""); err != nil {
				return err
			}
		}
	}
	now := nowUTC()
	res, err := r.db.ExecContext(context.Background(),
		`UPDATE providerConnections SET provider = ?, authType = ?, name = ?, data = ?, updatedAt = ? WHERE id = ?`,
		provider, authType, name, sealed, now, id,
	)
	if err != nil {
		return fmt.Errorf("replace provider connection %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("replace provider connection %s: no such connection", id)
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
	if provider == "" {
		return r.ListProviderConnections(context.Background(), nil, activeOnly)
	}
	return r.ListProviderConnections(context.Background(), []string{provider}, activeOnly)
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
