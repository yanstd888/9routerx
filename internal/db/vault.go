// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
// Credential sealing (F-5).
//
// A connection's secrets live in two places at once: `data` holds the JSON
// config the model resolver and dashboard read, and three sealed column pairs
// hold the credentials under envelope encryption. Only the five whitelisted
// fields below are ever sealed. Everything else — enabledModels, baseUrl,
// assignedModel, cooldown bookkeeping — stays plaintext on purpose: the model
// resolver walks providerConnections on every listing and must never depend on
// a decrypt.
//
// The vault is optional. With no master key configured the Repo seals nothing
// and every reader passes rows through untouched, so an existing install keeps
// behaving exactly as before.
package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/vault"
)

// The three sealed column pairs on providerConnections.
const (
	SlotSecret  = "secret"
	SlotToken   = "token"
	SlotRefresh = "refresh"
)

// providerSpecificSecretFields lists secret fields stored inside the `providerSpecificData` JSON object.
var providerSpecificSecretFields = []string{
	"copilotToken",
	"consoleApiKey",
	"alibabaConsoleCookie",
	"alibabaConsoleSecToken",
	"xiaomiMimoConsoleCookie",
	"qwenCloudCookie",
	"qwenCloudSecToken",
	"volcConsoleCookie",
	"volcCsrfToken",
	"ollamaUsageCookie",
	"ollamaCloudUsageCookie",
	"ollamaCloudCookie",
	"usageCookie",
	"accessToken",
	"refreshToken",
	"idToken",
	"grazieJwt",
	"apiKey",
	"secretAccessKey",
	"awsSecretAccessKey",
	"sessionToken",
	"awsSessionToken",
	"openCodeGoAuthCookie",
	"opencodeGoAuthCookie",
	"authCookie",
	// deepSeekCookie is the site's own session cookie for the DeepSeek Web
	// provider. It is a credential: the WAF reads it, and it decides whether
	// the site's document path answers the router or challenges it.
	"deepSeekCookie",
}

// slotFields maps each sealed slot to the whitelisted data fields it holds.
// The list is exhaustive on purpose: an unlisted field is config, not a
// credential, and sealing one would make a hot read path depend on the master
// key.
var slotFields = map[string][]string{
	SlotSecret:  {"apiKey", "clientSecret"},
	SlotToken:   {"accessToken", "authToken"},
	SlotRefresh: {"refreshToken"},
}

// slotColumns maps a slot to its (wrappedDEK, ciphertext) column pair. The
// column names are literals rather than derived so a rename cannot silently
// retarget an UPDATE at the wrong pair.
var slotColumns = map[string][2]string{
	SlotSecret:  {"secretWrappedDEK", "secretCiphertext"},
	SlotToken:   {"tokenWrappedDEK", "tokenCiphertext"},
	SlotRefresh: {"refreshWrappedDEK", "refreshCiphertext"},
}

// SealedSlots is the slot order every fixed-width sealed read and write uses.
var SealedSlots = []string{SlotSecret, SlotToken, SlotRefresh}

// sealedColumns is the fixed SELECT list every vault read needs, in slot order.
const sealedColumns = `secretWrappedDEK, secretCiphertext, tokenWrappedDEK, tokenCiphertext, refreshWrappedDEK, refreshCiphertext`

// SetVault attaches a vault to the Repo. A nil vault disables sealing.
func (r *Repo) SetVault(v *vault.Vault) { r.vault.Store(v) }

// Vault returns the attached vault, or nil when none is configured.
func (r *Repo) Vault() *vault.Vault {
	v, _ := r.vault.Load().(*vault.Vault)
	if v == nil {
		return nil
	}
	return v
}

// sealingEnabled reports whether this Repo encrypts credentials.
func (r *Repo) sealingEnabled() bool {
	v := r.Vault()
	return v != nil && v.Enabled()
}

// GetConnectionSealed reads one slot's sealed pair. ok is false when the row
// is missing or the slot was never sealed.
func (r *Repo) GetConnectionSealed(id, field string) (wrappedDEK, ciphertext string, ok bool, err error) {
	return getConnectionSealed(r.db, id, field)
}

// rowQuerier is the read half both *sql.DB and *sql.Tx satisfy, so the vault
// helpers can also run inside a caller's transaction.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// getConnectionSealed is GetConnectionSealed against a caller-chosen target.
func getConnectionSealed(q rowQuerier, id, field string) (wrappedDEK, ciphertext string, ok bool, err error) {
	cols, known := slotColumns[field]
	if !known {
		return "", "", false, fmt.Errorf("get connection sealed %s: unknown slot %q", id, field)
	}
	row := q.QueryRowContext(context.Background(),
		`SELECT `+cols[0]+`, `+cols[1]+` FROM providerConnections WHERE id = ? LIMIT 1`, id)
	if err = row.Scan(&wrappedDEK, &ciphertext); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("get connection sealed %s: %w", id, err)
	}
	return wrappedDEK, ciphertext, wrappedDEK != "" || ciphertext != "", nil
}

// SetConnectionSealed writes one slot's sealed pair with a single UPDATE. It
// never reads the row first: two background writers race on this table, and a
// read-modify-write here would let one clobber the other's column.
func (r *Repo) SetConnectionSealed(id, field, wrappedDEK, ciphertext string) error {
	return setConnectionSealed(r.db, id, field, wrappedDEK, ciphertext)
}

// SetConnectionSealedTx is SetConnectionSealed inside a caller's transaction.
// A restore inserts the connection and re-seals its credentials in one
// transaction: writing through r.db would either block on the open write
// transaction or land outside it and survive a rollback.
func (r *Repo) SetConnectionSealedTx(tx *sql.Tx, id, field, wrappedDEK, ciphertext string) error {
	return setConnectionSealed(tx, id, field, wrappedDEK, ciphertext)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// sealTarget is what the sealing helpers need from their statement target:
// both *sql.DB and *sql.Tx satisfy it, so a write can seal inside its own
// transaction instead of issuing statements on a separate connection.
type sealTarget interface {
	execer
	rowQuerier
}

func setConnectionSealed(e execer, id, field, wrappedDEK, ciphertext string) error {
	cols, known := slotColumns[field]
	if !known {
		return fmt.Errorf("set connection sealed %s: unknown slot %q", id, field)
	}
	res, err := e.Exec(
		`UPDATE providerConnections SET `+cols[0]+` = ?, `+cols[1]+` = ?, updatedAt = ? WHERE id = ?`,
		wrappedDEK, ciphertext, nowUTC(), id)
	if err != nil {
		return fmt.Errorf("set connection sealed %s/%s: %w", id, field, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("set connection sealed %s/%s: no such connection", id, field)
	}
	return nil
}

// ConnectionSealCandidate is a row still carrying a plaintext credential with
// no sealed slot written yet.
type ConnectionSealCandidate struct {
	ID   string
	Data string
}

// ListConnectionsNeedingSeal returns connections holding a whitelisted secret
// in `data` (either top-level or nested in providerSpecificData) that are not yet fully sealed
// (i.e. missing secretCiphertext/tokenCiphertext/refreshCiphertext, or still holding plaintext nested secrets
// even when top-level ciphertexts already exist).
func (r *Repo) ListConnectionsNeedingSeal(ctx context.Context) ([]ConnectionSealCandidate, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, data FROM providerConnections`)
	if err != nil {
		return nil, fmt.Errorf("list connections needing seal: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ConnectionSealCandidate
	for rows.Next() {
		var c ConnectionSealCandidate
		if err = rows.Scan(&c.ID, &c.Data); err != nil {
			return nil, fmt.Errorf("list connections needing seal: scan: %w", err)
		}
		if len(connSecretFields(c.Data)) > 0 {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// VaultCounts reports how many connections are sealed and how many still hold a
// plaintext credential, for the dashboard status route.
func (r *Repo) VaultCounts(ctx context.Context) (sealed, plaintext int, err error) {
	rows, err := r.db.QueryContext(ctx, `SELECT data, secretCiphertext, tokenCiphertext, refreshCiphertext FROM providerConnections`)
	if err != nil {
		return 0, 0, fmt.Errorf("vault counts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var data, secretCt, tokenCt, refreshCt string
		if err = rows.Scan(&data, &secretCt, &tokenCt, &refreshCt); err != nil {
			return 0, 0, fmt.Errorf("vault counts: scan: %w", err)
		}
		hasCiphertext := secretCt != "" || tokenCt != "" || refreshCt != ""
		hasPlaintext := len(connSecretFields(data)) > 0

		if hasCiphertext && !hasPlaintext {
			sealed++
		} else if !hasCiphertext && hasPlaintext {
			plaintext++
		} else if hasCiphertext && hasPlaintext {
			// Partially sealed (e.g. top-level sealed but nested unsealed) counts as plaintext/unsealed until fully sealed
			plaintext++
		} else {
			// Neither ciphertexts nor plaintext secrets (e.g. no credentials at all)
			// Traditionally considered sealed or plain? Let's check original behavior:
			// Original: secretCiphertext == '' && tokenCiphertext == '' && refreshCiphertext == '' was isPlain = 1.
			// But wait, if there are no secrets at all, was it counted as plain or sealed?
			// Original CASE WHEN secretCiphertext = '' ... THEN 1 ELSE 0 END counted empty ciphertexts as plain.
			// Wait, let's keep exact compatibility for rows without secrets or ciphertexts, or check what existing tests expect.
			plaintext++
		}
	}
	if err = rows.Err(); err != nil {
		return 0, 0, fmt.Errorf("vault counts: %w", err)
	}
	// Browser sessions are sealed by sessionvault into one column: "sv1:"
	// marks the sealed envelope, anything else is a plaintext row written
	// while the vault was disabled and never resealed. They are part of the
	// plaintext count, or the status would report an install as fully
	// encrypted while old session cookies sit readable at rest
	// (X-9a631ab9cf).
	var plainSessions int
	if err = r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM webexecSessions WHERE sessionData <> '' AND sessionData NOT LIKE 'sv1:%'`,
	).Scan(&plainSessions); err != nil {
		return 0, 0, fmt.Errorf("vault counts: sessions: %w", err)
	}
	plaintext += plainSessions
	return sealed, plaintext, nil
}

// sealConnectionData moves the whitelisted credentials out of a data payload
// and into the sealed columns, returning the redacted payload to store. It
// returns data unchanged when the vault is disabled or the payload is not a
// JSON object, so every writer keeps one code path.
func (r *Repo) sealConnectionData(id, data string) (string, error) {
	return r.sealConnectionDataOn(r.db, id, data)
}

// sealConnectionDataOn is sealConnectionData against a caller-chosen target:
// plain writers pass r.db, the transactional upsert passes its tx so the row
// never commits with a credential left behind in `data`.
func (r *Repo) sealConnectionDataOn(t sealTarget, id, data string) (string, error) {
	if !r.sealingEnabled() || data == "" {
		return data, nil
	}
	fields, ok := decodeObject(data)
	if !ok {
		return data, nil
	}
	sealedAny := false
	for _, slot := range SealedSlots {
		payload, taken := takeSlotFields(fields, slot)
		if !taken {
			continue
		}
		// If slot is SlotSecret, also check if there are nested providerSpecificData secret fields to include in the same secret slot payload!
		if slot == SlotSecret {
			if psd, ok := fields["providerSpecificData"].(map[string]any); ok {
				if payload == nil {
					payload = make(map[string]any)
				}
				for _, name := range providerSpecificSecretFields {
					if s, ok := psd[name].(string); ok && s != "" {
						payload["nested.providerSpecificData."+name] = s
						delete(psd, name)
					}
				}
			}
		}

		encoded, err := json.Marshal(payload)
		if err != nil {
			return data, fmt.Errorf("seal connection %s/%s: marshal: %w", id, slot, err)
		}
		wrapped, ciphertext, err := r.Vault().Seal(string(encoded))
		if err != nil {
			return data, fmt.Errorf("seal connection %s/%s: %w", id, slot, err)
		}
		if err = setConnectionSealed(t, id, slot, wrapped, ciphertext); err != nil {
			return data, err
		}
		// Redact exactly the sealed fields
		for name := range payload {
			if len(name) > 28 && name[:28] == "nested.providerSpecificData." {
				// already deleted from psd above
				continue
			}
			delete(fields, name)
		}
		sealedAny = true
	}

	// If there are unsealed nested providerSpecificData secret fields, merge them into SlotSecret
	if psd, ok := fields["providerSpecificData"].(map[string]any); ok {
		nestedPayload := make(map[string]any)
		for _, name := range providerSpecificSecretFields {
			if s, ok := psd[name].(string); ok && s != "" {
				nestedPayload["nested.providerSpecificData."+name] = s
				delete(psd, name)
			}
		}
		if len(nestedPayload) > 0 {
			secretWrapped, secretCt, _, err := getConnectionSealed(t, id, SlotSecret)
			if err != nil {
				return data, err
			}
			if secretWrapped != "" && secretCt != "" {
				// Never seal over a slot this key cannot open: a failed
				// rotation leaves the old ciphertext recoverable with the old
				// master key, and replacing it would destroy the row's
				// top-level credentials (X-eca20aac2f).
				plain, err := r.Vault().Open(secretWrapped, secretCt)
				if err != nil {
					return data, fmt.Errorf("seal connection %s/nested: open existing secret: %w", id, err)
				}
				existingDecoded, ok := decodeObject(plain)
				if !ok {
					return data, fmt.Errorf("seal connection %s/nested: existing secret is not a JSON object", id)
				}
				for k, v := range nestedPayload {
					existingDecoded[k] = v
				}
				nestedPayload = existingDecoded
			}
			encoded, err := json.Marshal(nestedPayload)
			if err != nil {
				return data, fmt.Errorf("seal connection %s/nested: marshal: %w", id, err)
			}
			wrapped, ciphertext, err := r.Vault().Seal(string(encoded))
			if err != nil {
				return data, fmt.Errorf("seal connection %s/nested: %w", id, err)
			}
			if err = setConnectionSealed(t, id, SlotSecret, wrapped, ciphertext); err != nil {
				return data, err
			}
			sealedAny = true
		}
	}

	if !sealedAny {
		return data, nil
	}
	redacted, err := json.Marshal(fields)
	if err != nil {
		return data, fmt.Errorf("seal connection %s: marshal redacted: %w", id, err)
	}
	return string(redacted), nil
}

// openConnectionData re-injects the sealed credentials into a data payload. A
// slot that fails to decrypt is left sealed and logged, and the payload is
// still returned with whatever did open — one bad row must never take the other
// connections down with it, and the row keeps its ciphertext for a later retry
// once the right key is back.
func (r *Repo) openConnectionData(id, data string, sealed [6]string) string {
	v := r.Vault()
	if v == nil {
		return data
	}
	fields, ok := decodeObject(data)
	if !ok {
		return data
	}
	opened := false
	for i, slot := range SealedSlots {
		wrapped, ciphertext := sealed[i*2], sealed[i*2+1]
		if wrapped == "" || ciphertext == "" {
			continue
		}
		plain, err := v.Open(wrapped, ciphertext)
		if err != nil {
			log.Warn("vault", "sealed credential could not be opened; row left untouched",
				"conn", id, "slot", slot, "error", err)
			continue
		}
		decoded, ok := decodeObject(plain)
		if !ok {
			log.Warn("vault", "sealed payload is not an object; row left untouched",
				"conn", id, "slot", slot)
			continue
		}
		for k, val := range decoded {
			if len(k) > 28 && k[:28] == "nested.providerSpecificData." {
				fieldName := k[28:]
				psd, ok := fields["providerSpecificData"].(map[string]any)
				if !ok {
					psd = make(map[string]any)
					fields["providerSpecificData"] = psd
				}
				psd[fieldName] = val
			} else {
				fields[k] = val
			}
		}
		opened = true
	}
	if !opened {
		return data
	}
	merged, err := json.Marshal(fields)
	if err != nil {
		return data
	}
	return string(merged)
}

// connSecretFields returns the whitelisted credential names present in a data
// payload with a non-empty string value (including nested providerSpecificData secret fields).
func connSecretFields(data string) []string {
	fields, ok := decodeObject(data)
	if !ok {
		return nil
	}
	var found []string
	for _, slot := range SealedSlots {
		for _, name := range slotFields[slot] {
			if s, ok := fields[name].(string); ok && s != "" {
				found = append(found, name)
			}
		}
	}
	if psd, ok := fields["providerSpecificData"].(map[string]any); ok {
		for _, name := range providerSpecificSecretFields {
			if s, ok := psd[name].(string); ok && s != "" {
				found = append(found, "providerSpecificData."+name)
			}
		}
	}
	return found
}

// takeSlotFields reports the non-empty string credentials for one slot.
func takeSlotFields(fields map[string]any, slot string) (payload map[string]any, taken bool) {
	for name, value := range fields {
		s, isString := value.(string)
		if !isString || s == "" || !slices.Contains(slotFields[slot], name) {
			continue
		}
		if payload == nil {
			payload = make(map[string]any, len(slotFields[slot]))
		}
		payload[name] = value
	}
	return payload, payload != nil
}

// payloadNamesSlot reports whether a data payload carries a credential for one
// sealed slot, top-level or (for the secret slot) nested in
// providerSpecificData. It mirrors what sealConnectionData would take, so a
// slot it says is unnamed is exactly one the seal leaves untouched.
func payloadNamesSlot(fields map[string]any, slot string) bool {
	if _, taken := takeSlotFields(fields, slot); taken {
		return true
	}
	if slot != SlotSecret {
		return false
	}
	psd, ok := fields["providerSpecificData"].(map[string]any)
	if !ok {
		return false
	}
	for _, name := range providerSpecificSecretFields {
		if s, ok := psd[name].(string); ok && s != "" {
			return true
		}
	}
	return false
}

// decodeObject parses a JSON object payload. Anything else (empty, a scalar, a
// list, malformed) returns ok=false so the caller leaves the row alone rather
// than mangling a shape it does not understand.
func decodeObject(raw string) (map[string]any, bool) {
	if raw == "" {
		return nil, false
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return nil, false
	}
	return fields, true
}

// hydrate re-injects sealed credentials into a connection's data payload.
//
// It costs one extra SELECT per row and only when the vault is enabled; a
// plaintext install reads exactly as before. The sealed columns may be absent
// on a database built by an older fixture, which is why a failed query
// degrades to "no sealed credentials" instead of failing the read.
// hydrate is hydrateContext for callers without a deadline. The error is
// returned, never swallowed: dispatching a lane without its credential
// because the sealed read failed must surface to the caller, exactly like
// the single-row reader. It is also logged with the connection id so the
// root cause survives even if a caller only reports a generic failure.
func (r *Repo) hydrate(conn *models.ProviderConnection) error {
	if err := r.hydrateContext(context.Background(), conn); err != nil {
		log.Warn("vault", "hydrate sealed credentials failed", "conn", conn.ID, "provider", conn.Provider, "error", err)
		return err
	}
	return nil
}

// hydrateContext is hydrate with the caller's deadline: a cancelled request
// must not keep waiting on the extra sealed-credential read.
func (r *Repo) hydrateContext(ctx context.Context, conn *models.ProviderConnection) error {
	if conn == nil || !r.sealingEnabled() {
		return nil
	}
	sealed, err := readSealedPairContext(ctx, r.db, conn.ID)
	if err != nil {
		return err
	}
	conn.Data = r.openConnectionData(conn.ID, conn.Data, sealed)
	return nil
}

// sealedPairFor reads all three sealed column pairs for one row.
func (r *Repo) sealedPairFor(id string) (sealed [6]string) {
	return readSealedPair(r.db, id)
}

// readSealedPair reads the sealed column pairs through a caller-chosen target,
// so a transaction sees its own uncommitted seal writes.
func readSealedPair(q rowQuerier, id string) (sealed [6]string) {
	sealed, err := readSealedPairContext(context.Background(), q, id)
	if err != nil {
		log.Warn("vault", "read sealed credentials failed", "conn", id, "error", err)
	}
	return sealed
}

// readSealedPairContext is readSealedPair with the caller's deadline. A failed
// read still degrades to "no sealed credentials" (older fixtures may not have
// the columns), but cancellation is returned instead of being swallowed.
func readSealedPairContext(ctx context.Context, q rowQuerier, id string) ([6]string, error) {
	var raw [6]sql.NullString
	row := q.QueryRowContext(ctx, `SELECT `+sealedColumns+` FROM providerConnections WHERE id = ? LIMIT 1`, id)
	if err := row.Scan(&raw[0], &raw[1], &raw[2], &raw[3], &raw[4], &raw[5]); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return [6]string{}, ctxErr
		}
		if errors.Is(err, sql.ErrNoRows) {
			return [6]string{}, nil
		}
		if strings.Contains(err.Error(), "no such column") {
			// Legacy fixture without sealed columns: degrade, but say so.
			log.Warn("vault", "sealed columns absent; row read as plaintext", "conn", id, "error", err)
			return [6]string{}, nil
		}
		// A real read failure must surface, not degrade to "no sealed
		// credentials" and dispatch the lane without its token.
		return [6]string{}, fmt.Errorf("read sealed credentials for %s: %w", id, err)
	}
	// Match the list reader: a NULL anywhere makes the tuple unusable.
	var sealed [6]string
	for i, v := range raw {
		if !v.Valid {
			log.Warn("vault", "sealed slot NULL; row read as plaintext", "conn", id)
			return [6]string{}, nil
		}
		sealed[i] = v.String
	}
	return sealed, nil
}

// sealOnWrite moves any plaintext credential in data into the sealed columns
// and returns the payload to store. Writers call it once the row exists, so a
// create is insert-then-seal and an update is seal-then-write. A vault-less
// install gets data back unchanged and issues no statement at all.
func (r *Repo) sealOnWrite(id, data string) (string, error) {
	return r.sealConnectionData(id, data)
}
