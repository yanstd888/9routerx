// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/keikey"
	"github.com/yanstd888/9routerx/internal/models"
)

// errNoSuchApiKey signals an update that matched no row.
var errNoSuchApiKey = errors.New("no such api key")

// ValidateApiKey checks if the given API key exists and is active.
// Legacy plaintext path; hashed rows are resolved through
// FindApiKeyByLookup plus an argon2id verification.
func (r *Repo) ValidateApiKey(key string) (bool, error) {
	var active int
	err := r.db.QueryRowContext(context.Background(), "SELECT isActive FROM apiKeys WHERE key = ? LIMIT 1", key).Scan(&active)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return active == 1, nil
}

const apiKeyColumns = `SELECT id, key, name, machineId, isActive, createdAt,
	rateLimitRPM, rateLimitTPM, rateLimitConcurrency,
	tokenQuota, queueTimeoutMs,
	keyHash, lookupHash, keyDisplay,
	expiresAt, lastUsedAt, usedCount, metadata, planId,
	limitMicros, limitTokens, budgetPeriod, alertPct, hardCutoff`

// apiKeyColumnsLegacy is the pre-F-2 read: everything above except the five
// budget columns.
const apiKeyColumnsLegacy = `SELECT id, key, name, machineId, isActive, createdAt,
	rateLimitRPM, rateLimitTPM, rateLimitConcurrency,
	tokenQuota, queueTimeoutMs,
	keyHash, lookupHash, keyDisplay,
	expiresAt, lastUsedAt, usedCount, metadata, planId`

// apiKeyColumnsPerKey is the full read plus the serenhope per-key governance
// columns (port(serenhope)): daily cost accounting, IP whitelist, per-key
// system prompt, endpoint permissions, and the per-interval request cap.
const apiKeyColumnsPerKey = apiKeyColumns + `,
	dailyCostLimit, costSpent, costDay,
	ipWhitelist, systemPrompt, permissions,
	requestLimit, usedRequests, requestResetInterval, requestResetAt`

// apiKeySchemaLevel names how much of the apiKeys governance column set the
// table in hand carries. The levels stack: a table that answers the per-key
// read also carries the budget columns, and a budget table also carries the
// base ones. The level exists because the gateway runs against databases it
// did not create — a shared 9Router Pro file may predate either set — and a
// key read must degrade to the columns the table actually has rather than
// failing every listing.
type apiKeySchemaLevel int

const (
	apiKeySchemaLegacy apiKeySchemaLevel = iota // pre-F-2 columns only
	apiKeySchemaBudget                          // + F-2 budget columns
	apiKeySchemaPerKey                          // + serenhope per-key columns
)

// perKeyColumnsPresent reports whether the apiKeys table carries the serenhope
// per-key governance columns. The answer is cached because it is a property of
// the schema, which does not change while the process runs — the same caching
// budgetColumnsPresent applies to its own probe.
func (r *Repo) perKeyColumnsPresent() bool {
	if r == nil || r.db == nil {
		return false
	}
	return r.perKeyColsProbe.present(func() (bool, error) {
		return columnPresent(r.db, "apiKeys", "dailyCostLimit")
	})
}

// usageTeamColumnPresent reports whether usageHistory carries the tenant
// cost-center column (billingTeamId). The probe is cached like its apiKeys
// siblings: the answer is a property of the schema, and the insert path pays
// it once per Repo instead of once per ledger row.
func (r *Repo) usageTeamColumnPresent() bool {
	if r == nil || r.db == nil {
		return false
	}
	return r.usageTeamColProbe.present(func() (bool, error) {
		return columnPresent(r.db, "usageHistory", "billingTeamId")
	})
}

// budgetColumnsPresent reports whether the apiKeys table carries the F-2 budget
// columns. The answer is cached because it is a property of the schema, which
// does not change while the process runs, and the probe sits on the dashboard's
// boot path.
func (r *Repo) budgetColumnsPresent() bool {
	if r == nil || r.db == nil {
		return false
	}
	return r.budgetColsProbe.present(func() (bool, error) {
		return columnPresent(r.db, "apiKeys", "limitMicros")
	})
}

// apiKeySchema resolves the level the apiKeys table in hand supports: the
// per-key read when the serenhope columns exist, otherwise the budget read
// when the F-2 columns exist, otherwise the pre-F-2 read.
func (r *Repo) apiKeySchema() apiKeySchemaLevel {
	if r.perKeyColumnsPresent() {
		return apiKeySchemaPerKey
	}
	if r.budgetColumnsPresent() {
		return apiKeySchemaBudget
	}
	return apiKeySchemaLegacy
}

// apiKeyColumnsFor returns the key read for the schema in hand. A legacy
// database reads every key with its budget and per-key axes at zero rather
// than failing the whole listing — the same degradation quotaResetId already
// gets.
func (r *Repo) apiKeyColumnsFor() string {
	switch r.apiKeySchema() {
	case apiKeySchemaPerKey:
		return apiKeyColumnsPerKey
	case apiKeySchemaBudget:
		return apiKeyColumns
	default:
		return apiKeyColumnsLegacy
	}
}

// apiKeyScan returns the Scan destinations for the key read plus an applier
// that must run after Scan has filled the nullable columns.
//
// level selects between the three reads, so the destination count always
// matches the column count of the query that produced the row. Passing the
// full destinations against a narrower row is a scan error, not a zero —
// which is how the legacy-schema test caught this.
func apiKeyScan(k *models.APIKey, level apiKeySchemaLevel) (dest []any, apply func()) {
	var nameVal, machineVal sql.NullString
	var rateRPM, rateTPM, rateConc sql.NullInt64
	var tokenQuota, queueTimeout sql.NullInt64
	var keyHash, lookupHash, keyDisplay sql.NullString
	var expiresAt, lastUsedAt, metadata sql.NullString
	var usedCount sql.NullInt64
	var planID sql.NullString
	// F-2 per-period budget. limitMicros and limitTokens are plain int64 on
	// the model rather than pointers: 0 is the meaningful "not set" value, so
	// there is no NULL to preserve.
	var limitMicros, limitTokens int64
	var budgetPeriod string
	var alertPct, hardCutoff int
	// serenhope per-key governance columns. Every column in the set carries a
	// DEFAULT, so a row written before the columns existed scans as zero
	// values — the same "0 means unset" convention the budget columns use.
	var dailyCostLimit, costSpent float64
	var costDay, ipWhitelist, systemPrompt, permissions string
	var requestLimit, usedRequests int64
	var requestResetInterval int
	var requestResetAt string
	dest = []any{&k.ID, &k.Key, &nameVal, &machineVal, &k.IsActive, &k.CreatedAt,
		&rateRPM, &rateTPM, &rateConc, &tokenQuota, &queueTimeout, &keyHash, &lookupHash, &keyDisplay,
		&expiresAt, &lastUsedAt, &usedCount, &metadata, &planID}
	if level >= apiKeySchemaBudget {
		dest = append(dest, &limitMicros, &limitTokens, &budgetPeriod, &alertPct, &hardCutoff)
	}
	if level >= apiKeySchemaPerKey {
		dest = append(dest, &dailyCostLimit, &costSpent, &costDay,
			&ipWhitelist, &systemPrompt, &permissions,
			&requestLimit, &usedRequests, &requestResetInterval, &requestResetAt)
	}
	apply = func() {
		applyApiKeyNulls(k, nameVal, machineVal, rateRPM, rateTPM, rateConc, tokenQuota, queueTimeout, usedCount,
			keyHash, lookupHash, keyDisplay, expiresAt, lastUsedAt, metadata, planID)
		if level >= apiKeySchemaBudget {
			k.LimitMicros = limitMicros
			k.LimitTokens = limitTokens
			k.BudgetPeriod = budgetPeriod
			k.AlertPct = alertPct
			k.HardCutoff = hardCutoff != 0
		}
		if level >= apiKeySchemaPerKey {
			k.DailyCostLimit = dailyCostLimit
			k.CostSpent = costSpent
			k.CostDay = costDay
			k.IPWhitelist = ipWhitelist
			k.SystemPrompt = systemPrompt
			k.Permissions = permissions
			k.RequestLimit = requestLimit
			k.UsedRequests = usedRequests
			k.RequestResetInterval = requestResetInterval
			k.RequestResetAt = requestResetAt
		}
	}
	return dest, apply
}

// applyApiKeyNulls copies the scanned nullable columns onto the model.
func applyApiKeyNulls(k *models.APIKey, nameVal, machineVal sql.NullString,
	rateRPM, rateTPM, rateConc, tokenQuota, queueTimeout, usedCount sql.NullInt64,
	keyHash, lookupHash, keyDisplay sql.NullString,
	expiresAt, lastUsedAt, metadata, planID sql.NullString) {
	if nameVal.Valid {
		k.Name = &nameVal.String
	}
	if machineVal.Valid {
		k.MachineID = &machineVal.String
	}
	if rateRPM.Valid {
		v := int(rateRPM.Int64)
		k.RateLimitRPM = &v
	}
	if rateTPM.Valid {
		v := int(rateTPM.Int64)
		k.RateLimitTPM = &v
	}
	if rateConc.Valid {
		v := int(rateConc.Int64)
		k.RateLimitConcurrency = &v
	}
	if tokenQuota.Valid {
		v := int(tokenQuota.Int64)
		k.TokenQuota = &v
	}
	if queueTimeout.Valid {
		v := int(queueTimeout.Int64)
		k.QueueTimeoutMs = &v
	}
	if keyHash.Valid {
		k.KeyHash = &keyHash.String
	}
	if lookupHash.Valid {
		k.LookupHash = &lookupHash.String
	}
	if keyDisplay.Valid {
		k.KeyDisplay = &keyDisplay.String
	}
	if expiresAt.Valid {
		k.ExpiresAt = &expiresAt.String
	}
	if lastUsedAt.Valid {
		k.LastUsedAt = &lastUsedAt.String
	}
	if usedCount.Valid {
		v := int(usedCount.Int64)
		k.UsedCount = &v
	}
	if metadata.Valid {
		k.Metadata = &metadata.String
	}
	if planID.Valid {
		k.PlanID = &planID.String
	}
}

// GetApiKeyByKey retrieves detailed APIKey information by plaintext key.
// Kept for legacy rows whose `key` column still holds the secret; hashed
// rows have a blank `key` and are found via FindApiKeyByLookup.
func (r *Repo) GetApiKeyByKey(key string) (*models.APIKey, error) {
	return r.queryApiKey("FROM apiKeys WHERE key = ? LIMIT 1", key)
}

// FindApiKeyByLookup retrieves an APIKey by its SHA-256 lookup hash (F-6).
// This is the primary lookup path for hashed rows; it never compares
// plaintext. It returns (nil, nil) when no row matches.
func (r *Repo) FindApiKeyByLookup(lookupHash string) (*models.APIKey, error) {
	if lookupHash == "" {
		return nil, nil
	}
	return r.queryApiKey("FROM apiKeys WHERE lookupHash = ? LIMIT 1", lookupHash)
}

// queryApiKey runs a single-row apiKeys read and maps the scanned columns.
func (r *Repo) queryApiKey(whereClause string, arg string) (*models.APIKey, error) {
	var apiKey models.APIKey
	level := r.apiKeySchema()
	dest, apply := apiKeyScan(&apiKey, level)
	err := r.db.QueryRowContext(context.Background(), r.apiKeyColumnsFor()+" "+whereClause, arg).Scan(dest...)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get api key: %w", err)
	}
	apply()
	return &apiKey, nil
}

// hashedKeyPrefix marks a `key` column as a hashed row standing in for the
// original secret. `apiKeys.key` is TEXT UNIQUE NOT NULL, so every row cannot
// simply be blanked to the same value — the second hashed key would collide
// with the first. The sentinel is derived from that row's lookup hash, which
// makes it unique per row, and carries a prefix no client ever sends, so a
// legacy `WHERE key = ?` lookup can never authenticate against it.
const hashedKeyPrefix = "\x00argon2id:"

func hashedKeySentinel(lookupHash string) string {
	return hashedKeyPrefix + lookupHash
}

// IsHashedKeyRow reports whether a row is a pre-#199 hashed row: its `key`
// column holds the sentinel rather than a secret, so the plaintext is
// unrecoverable. Such a row still authenticates through its argon2id verifier
// (see middleware.resolveApiKey) but cannot be revealed in the dashboard.
func IsHashedKeyRow(k *models.APIKey) bool {
	return k != nil && strings.HasPrefix(k.Key, hashedKeyPrefix)
}

// LedgerIdentity returns the secret spelling historical usage rows may
// carry for this key: the plaintext for a legacy row, the mask recorded at
// issuance for a hash-only row. It is a matching spelling, not an identity
// — masks collide between distinct short keys, so new ledger rows are
// attributed by LedgerKeyID and readers match every spelling in
// ledgerSpellingsFor.
func LedgerIdentity(k *models.APIKey) string {
	if k == nil {
		return ""
	}
	if !IsHashedKeyRow(k) && k.Key != "" {
		return k.Key
	}
	if k.KeyDisplay != nil {
		return *k.KeyDisplay
	}
	return ""
}

// ledgerKeyIDPrefix namespaces the per-key ledger identity written into
// usageHistory.clientKey. The prefix keeps it disjoint from every mask or
// raw-key spelling a historical row can carry.
const ledgerKeyIDPrefix = "kid:"

// LedgerKeyID returns the stable per-key ledger identity: the key row's id,
// namespaced. It is independent of the display mask (which collides for
// short custom keys) and survives secret rotation, which keeps the row id
// and its usage history. Empty when the row has no id.
func LedgerKeyID(k *models.APIKey) string {
	if k == nil || k.ID == "" {
		return ""
	}
	return ledgerKeyIDPrefix + k.ID
}

// LedgerMask returns the masked spelling for the key, preferring the mask
// stored on the row (keyDisplay) over re-deriving one from the plaintext:
// the stored value is the spelling historical rows were actually written
// with, and shape inference on a re-masked value is how short-key masks
// used to collapse into each other.
func LedgerMask(k *models.APIKey) string {
	if k == nil {
		return ""
	}
	if k.KeyDisplay != nil && *k.KeyDisplay != "" {
		return *k.KeyDisplay
	}
	if !IsHashedKeyRow(k) && k.Key != "" {
		return handlerutil.MaskAPIKey(k.Key)
	}
	return ""
}

// ledgerSpellings is every spelling a usageHistory row can carry for one
// key, split by column: clientKey holds the client attribution, apiKey the
// provider credential this build writes (or the client key the upstream
// Next.js dashboard wrote). Readers match the union so historical rows
// keep counting after the identity change.
type ledgerSpellings struct {
	client []string
	api    []string
}

func dedupeSpellings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// derivedMaskFromDisplay reconstructs the reduced MaskAPIKey spelling a
// hash-only row's historical usage rows carry, from its bullet display
// alone. The bullet count encodes the plaintext length, and for a 13–23
// rune key MaskAPIKey is exactly head4 + "***" + tail2, both of which the
// display reveals — so the derivation is exact, not a guess. Longer keys
// mask to the 8+4 form whose head the display does not reveal; those rows
// match through the stored display spelling itself when it predates the
// bullet format, and are otherwise part of the ambiguous-history residual.
func derivedMaskFromDisplay(display string) string {
	head, rest, ok := strings.Cut(display, "•")
	if !ok {
		return ""
	}
	tail := strings.TrimLeft(rest, "•")
	// rest excludes the bullet Cut consumed, hence the +1.
	bullets := 1 + handlerutil.RuneCount(rest) - handlerutil.RuneCount(tail)
	total := handlerutil.RuneCount(head) + bullets + handlerutil.RuneCount(tail)
	if handlerutil.RuneCount(head) != 4 || handlerutil.RuneCount(tail) != 4 || total < 13 || total >= 24 {
		return ""
	}
	return head + "***" + handlerutil.RuneSuffix(tail, 2)
}

// ledgerSpellingsFor resolves a key row's spellings: the kid identity new
// rows are written with, the stored display mask, the current mask, the
// pre-#888 legacy mask historical rows carry, and (apiKey column only)
// the raw plaintext a legacy/Next.js row may hold.
func ledgerSpellingsFor(k *models.APIKey) ledgerSpellings {
	if k == nil {
		return ledgerSpellings{}
	}
	display := ""
	if k.KeyDisplay != nil {
		display = *k.KeyDisplay
	}
	if IsHashedKeyRow(k) || k.Key == "" {
		derived := derivedMaskFromDisplay(display)
		return ledgerSpellings{
			client: dedupeSpellings([]string{LedgerKeyID(k), display, derived}),
			api:    dedupeSpellings([]string{display, derived}),
		}
	}
	masked := handlerutil.MaskAPIKey(k.Key)
	legacy := handlerutil.LegacyMaskAPIKey(k.Key)
	return ledgerSpellings{
		client: dedupeSpellings([]string{LedgerKeyID(k), display, masked, legacy}),
		api:    dedupeSpellings([]string{k.Key, display, masked, legacy}),
	}
}

// resolveLedgerSpellings maps the identity a caller holds — a kid ledger
// identity, a raw secret, or a stored mask — to the row's full spelling
// set when the row can be found, so budget/quota readers attribute new
// kid rows and historical mask rows to the same key. An unresolvable
// value degrades to its own raw spellings.
func (r *Repo) resolveLedgerSpellings(identity string) (ledgerSpellings, string) {
	if id, ok := strings.CutPrefix(identity, ledgerKeyIDPrefix); ok && id != "" {
		if row, err := r.GetApiKeyByID(id); err == nil && row != nil {
			return ledgerSpellingsFor(row), row.ID
		}
		return ledgerSpellings{client: []string{identity}}, id
	}
	if row, err := r.GetApiKeyByKey(identity); err == nil && row != nil {
		return ledgerSpellingsFor(row), row.ID
	}
	return ledgerSpellingsForRaw(identity), ""
}

// ledgerSpellingsForRaw resolves spellings from a bare secret (or a stored
// mask passed where a secret was expected): the value itself plus both
// mask generations. No kid identity — a bare secret does not name a row.
func ledgerSpellingsForRaw(raw string) ledgerSpellings {
	if raw == "" {
		return ledgerSpellings{}
	}
	masked := handlerutil.MaskAPIKey(raw)
	legacy := handlerutil.LegacyMaskAPIKey(raw)
	return ledgerSpellings{
		client: dedupeSpellings([]string{raw, masked, legacy}),
		api:    dedupeSpellings([]string{raw, masked, legacy}),
	}
}

// DisplayMask returns the operator-facing masked form of a key, in the one
// bullet format the dashboard renders (keikey.Mask: head 4 + bullets +
// tail 4, "***" for short keys). A stored keyDisplay is never returned
// verbatim unless it is already a bullet mask with a bounded reveal: rows
// written before #888 stored the 8+4 "***" mask, which for a 9–12 rune
// key discloses the whole secret, and an imported display column can hold
// anything. Those values are reduced to the short-key reveal (head 4 +
// tail 2) or re-masked, so no listing can hand back a usable credential.
// Ledger attribution does not use this value — see LedgerKeyID — so
// redacting it cannot orphan the key's spend.
func DisplayMask(k *models.APIKey) string {
	if k == nil {
		return ""
	}
	if k.KeyDisplay != nil && *k.KeyDisplay != "" {
		display := *k.KeyDisplay
		if strings.Contains(display, "•") {
			head, tail, _ := strings.Cut(display, "•")
			tail = strings.TrimLeft(tail, "•")
			if handlerutil.RuneCount(head) <= 6 && handlerutil.RuneCount(tail) <= 4 && !strings.Contains(tail, "•") {
				return display
			}
			return keikey.Mask(display)
		}
		if strings.Contains(display, "…") {
			// Ellipsis mask from an older build: bounded reveal already,
			// rendered in the bullet format like every other display.
			head, tail, _ := strings.Cut(display, "…")
			if handlerutil.RuneCount(head) <= 6 && handlerutil.RuneCount(tail) <= 4 {
				return head + "•••" + tail
			}
			return keikey.Mask(display)
		}
		if handlerutil.IsMaskedAPIKey(display) {
			if display == "***" {
				return display
			}
			head, tail, _ := strings.Cut(display, "***")
			return handlerutil.RunePrefix(head, 4) + "•••" + handlerutil.RuneSuffix(tail, 2)
		}
		return keikey.Mask(display)
	}
	if !IsHashedKeyRow(k) && k.Key != "" {
		return keikey.Mask(k.Key)
	}
	return "***"
}

// DisplayMaskPtr is DisplayMask as a pointer, for listing shapes that
// carry the display as an optional field.
func DisplayMaskPtr(k *models.APIKey) *string {
	mask := DisplayMask(k)
	return &mask
}

// HashApiKeyRow fills the F-6 hash columns for a row and replaces the
// plaintext `key` column with the hashed-row sentinel. A sentinel `key` is how
// a hashed row is recognised; legacy rows keep their plaintext and
// authenticate through GetApiKeyByKey until this runs. After it runs the secret
// exists only as an argon2id verifier and a masked display value.
func (r *Repo) HashApiKeyRow(id, keyHash, lookupHash, keyDisplay string) error {
	res, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET key = ?, keyHash = ?, lookupHash = ?, keyDisplay = ? WHERE id = ?`,
		hashedKeySentinel(lookupHash), keyHash, lookupHash, keyDisplay, id,
	)
	if err != nil {
		return fmt.Errorf("hash api key row %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("hash api key row %s: %w", id, errNoSuchApiKey)
	}
	return nil
}

// GetApiKeyByID retrieves one key by its row id rather than by its secret.
// The dashboard policy editor uses it so a partial update can read the current
// values without ever touching the credential columns.
func (r *Repo) GetApiKeyByID(id string) (*models.APIKey, error) {
	return r.queryApiKey("FROM apiKeys WHERE id = ? LIMIT 1", id)
}

// APIKeyIDsExist batch-checks which of the given IDs exist in apiKeys, in a
// single query. Returns a set of existing IDs — missing IDs are simply absent.
// Eliminates the per-ID SELECT calls that dominated import time for large
// bundles.
func (r *Repo) APIKeyIDsExist(ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return map[string]bool{}, nil
	}
	out := make(map[string]bool, len(ids))
	for _, chunk := range chunkIDs(ids) {
		got, err := r.apiKeyIDsExistChunk(chunk)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

// apiKeyIDsExistChunk runs one bounded IN query.
func (r *Repo) apiKeyIDsExistChunk(ids []string) (map[string]bool, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	//#nosec G202 -- only fixed "?" placeholders are concatenated; ids are bound args
	query := `SELECT id FROM apiKeys WHERE id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
	rows, err := r.db.QueryContext(context.Background(), query, args...)
	if err != nil {
		return nil, fmt.Errorf("db: api key ids exist: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("db: scan api key id: %w", err)
		}
		out[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: iterate api key ids: %w", err)
	}
	return out, nil
}

// RotateApiKeySecret replaces a row's secret with a fresh argon2id verifier and
// the mask recorded for it.
//
// The plaintext never reaches the row: `key` becomes the per-row sentinel, so a
// database dump after a rotation exposes no usable credential. The verifier and
// lookup index replace the old pair in the same statement, which is what makes
// the previous secret stop authenticating the moment the cache entry is
// invalidated.
func (r *Repo) RotateApiKeySecret(id, keyHash, lookupHash, keyDisplay string) error {
	res, err := r.db.ExecContext(context.Background(),
		`UPDATE apiKeys SET key = ?, keyHash = ?, lookupHash = ?, keyDisplay = ? WHERE id = ?`,
		hashedKeySentinel(lookupHash), keyHash, lookupHash, keyDisplay, id,
	)
	if err != nil {
		return fmt.Errorf("rotate api key secret %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("rotate api key secret %s: %w", id, errNoSuchApiKey)
	}
	return nil
}

// SetApiKeyDisplay records the masked form of a row's secret without touching
// the secret itself.
func (r *Repo) SetApiKeyDisplay(id, keyDisplay string) error {
	res, err := r.db.ExecContext(context.Background(), `UPDATE apiKeys SET keyDisplay = ? WHERE id = ?`, keyDisplay, id)
	if err != nil {
		return fmt.Errorf("set api key display %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("set api key display %s: %w", id, errNoSuchApiKey)
	}
	return nil
}
