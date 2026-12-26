// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrSettingsRollbackCredential refuses a rollback of a masked credential key:
// the stored value is masked, so restoring it would clobber the live secret.
var ErrSettingsRollbackCredential = errors.New("credential keys cannot be rolled back")

// ErrSettingsRollbackInvalidEntry marks a history row whose stored value cannot
// be restored (legacy truncated payload). Retrying or restoring the database
// cannot recover the missing bytes, so the handler answers 400, not 500.
var ErrSettingsRollbackInvalidEntry = errors.New("history entry is not restorable")

// Settings history (E3): every write to the settings blob snapshots the keys
// it touched — old value, new value, source — into settingsHistory, capped at
// 100 entries per key. The rollback endpoint restores one key's old value and
// records the rollback as its own history entry, so the trail never has a gap.
//
// DILARANG snapshot raw credentials: keys whose name smells like a secret
// (password, token, secret, key-hash) are masked in both images before the
// row lands, so the history table can never leak the bcrypt hash or an OIDC
// client secret.

const settingsHistoryPerKey = 100

// maskedSettingKeys are the settings keys whose values are credential
// material — their history entries carry a fixed mask instead of the values.
var maskedSettingKeys = []string{"password", "dashboardPasswordHash", "oidcClientSecret", "mitmSudoEncrypted", "jwtSecret", "totp", "tunnelToken", "tunnelCfApiToken", "tailscaleAuthKey", "proxyUrl"}

func isMaskedSettingKey(key string) bool {
	lower := strings.ToLower(key)
	for _, masked := range maskedSettingKeys {
		// Both sides are lowercased: the list is camelCase, the key is not, and
		// a case mismatch would store the credential in clear (F-0c7eb1a552).
		if strings.Contains(lower, strings.ToLower(masked)) {
			return true
		}
	}
	return false
}

// fullSettingValue renders a value for the rollback payload: credentials
// become a fixed mask, everything else is the whole JSON re-encoding.
func fullSettingValue(key string, value any) string {
	if isMaskedSettingKey(key) {
		return "[masked]"
	}
	b, err := json.Marshal(value)
	if err != nil {
		return "[unencodable]"
	}
	return string(b)
}

// maskSettingValue renders a value for history display: the full image
// capped at 4KB so one noisy key cannot bloat the table or the API reply.
// The cap is display-only; rollback reads oldValueFull, never this.
func maskSettingValue(key string, value any) string {
	out := fullSettingValue(key, value)
	if len(out) > 4096 {
		out = out[:4096] + "…"
	}
	return out
}

// recordSettingsHistory snapshots the keys a write touched. Called inside the
// updateSettings mutex; best-effort — a history failure must not fail the
// settings write.
func (r *Repo) recordSettingsHistoryDiff(before, after map[string]any) {
	if r.db == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for key, newValue := range after {
		oldValue, present := before[key]
		if present {
			if fmt.Sprint(oldValue) == fmt.Sprint(newValue) {
				continue
			}
		}
		oldStr := maskSettingValue(key, oldValue)
		newStr := maskSettingValue(key, newValue)
		if _, err := r.db.ExecContext(context.Background(),
			`INSERT INTO settingsHistory (key, oldValue, oldValueFull, newValue, source, at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			key, oldStr, fullSettingValue(key, oldValue), newStr, "write", now,
		); err != nil {
			return
		}
		// Retention: cap at settingsHistoryPerKey entries per key.
		_, _ = r.db.ExecContext(context.Background(),
			`DELETE FROM settingsHistory WHERE key = ? AND id NOT IN
			 (SELECT id FROM settingsHistory WHERE key = ? ORDER BY id DESC LIMIT ?)`,
			key, key, settingsHistoryPerKey,
		)
	}
}

// SettingsHistoryEntry is one row of the settings history.
type SettingsHistoryEntry struct {
	ID       int64  `json:"id"`
	Key      string `json:"key"`
	OldValue string `json:"oldValue"`
	NewValue string `json:"newValue"`
	Source   string `json:"source"`
	At       string `json:"at"`
}

// GetSettingsHistory returns the newest entries for one key (or all keys
// when the key is empty), capped at 100.
func (r *Repo) GetSettingsHistory(key string, limit int) ([]SettingsHistoryEntry, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("settings history: nil repo")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	ctx := context.Background()
	var rows *sql.Rows
	var err error
	if key == "" {
		rows, err = r.db.QueryContext(ctx,
			`SELECT id, key, oldValue, newValue, source, at FROM settingsHistory ORDER BY id DESC LIMIT ?`,
			limit)
	} else {
		rows, err = r.db.QueryContext(ctx,
			`SELECT id, key, oldValue, newValue, source, at FROM settingsHistory
			 WHERE key = ? ORDER BY id DESC LIMIT ?`, key, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("settings history: query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []SettingsHistoryEntry{}
	for rows.Next() {
		var e SettingsHistoryEntry
		if err := rows.Scan(&e.ID, &e.Key, &e.OldValue, &e.NewValue, &e.Source, &e.At); err != nil {
			return nil, fmt.Errorf("settings history: scan: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RollbackSettingsKey restores one key's old value from a history row and
// records the rollback as its own entry. The key must not be a credential
// key (those are masked in the history, so their old value is unrecoverable
// by design — rotating the credential again is the rollback).
func (r *Repo) RollbackSettingsKey(entryID int64, source string) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("settings rollback: nil repo")
	}
	var key, oldValue string
	// oldValueFull is the uncapped payload; rows written before it existed
	// fall back to the display image (whole unless it was capped).
	err := r.db.QueryRowContext(context.Background(),
		`SELECT key, COALESCE(NULLIF(oldValueFull, ''), oldValue) FROM settingsHistory WHERE id = ?`, entryID,
	).Scan(&key, &oldValue)
	if err != nil {
		return fmt.Errorf("settings rollback: read history %d: %w", entryID, err)
	}
	if isMaskedSettingKey(key) {
		return fmt.Errorf("%w: %s must be rotated in the panel instead", ErrSettingsRollbackCredential, key)
	}
	var value any
	if err := json.Unmarshal([]byte(oldValue), &value); err != nil {
		return fmt.Errorf("%w: stored old value is not JSON: %w", ErrSettingsRollbackInvalidEntry, err)
	}
	if err := r.UpdateSettingsRaw(map[string]any{key: value}); err != nil {
		return fmt.Errorf("settings rollback: apply: %w", err)
	}
	// The rollback is its own history entry (UpdateSettingsRaw already
	// recorded the write), so the trail has no gap.
	return nil
}
