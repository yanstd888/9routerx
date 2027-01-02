// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"
)

// settingsReadCacheTTL bounds how long a per-request settings read (the
// guardrail kill-switch, the global rate-limit fallback) reuses its answer.
// updateSettings bumps settingsGen on every write, so a change lands on the
// very next read; the TTL only backstops writers that touch the row directly.
const settingsReadCacheTTL = 5 * time.Second

// settingsFlagSnapshot is one cached boolean derived from the settings blob.
type settingsFlagSnapshot struct {
	gen   uint64
	at    time.Time
	value bool
}

// rateLimitDefaultsSnapshot is one cached RateLimitDefaults and the settings
// generation it was read at.
type rateLimitDefaultsSnapshot struct {
	gen   uint64
	at    time.Time
	value RateLimitDefaults
}

// settingsWriteMu serialises the settings read-modify-write cycle.
//
// The settings row is one JSON blob: a writer reads it, merges its own keys
// into it and writes it back. Two writers that interleave lose one another's
// keys, so the whole cycle runs under one lock.
var settingsWriteMu sync.Mutex

// updateSettings merges into the settings row under the write lock.
//
// The merge runs on the row as it is, so a writer that has to change a nested
// key does not read the row itself. A row that cannot be read is not
// replaced: the merge would write back only its own keys and drop everything
// else the operator had set.
func (r *Repo) updateSettings(merge func(existing map[string]any) error) error {
	settingsWriteMu.Lock()
	defer settingsWriteMu.Unlock()

	// The mutex only serialises writers in this process. The read-merge-write
	// cycle also runs against the database file, which another process (the
	// gateway, a second CLI) can write at any moment, so it runs inside a
	// BEGIN IMMEDIATE transaction: SQLite takes the write lock before the read,
	// and a writer elsewhere cannot interleave and lose the merge's keys.
	ctx := context.Background()
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("update settings: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin settings write: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	var rawData string
	err = conn.QueryRowContext(ctx, `SELECT data FROM settings WHERE id = 1`).Scan(&rawData)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("update settings: %w", err)
	}
	existing := make(map[string]any)
	if rawData != "" {
		if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
			return fmt.Errorf("update settings: unmarshal settings data: %w", err)
		}
		if existing == nil {
			existing = make(map[string]any)
		}
	}
	// Settings history (E3): snapshot the pre-merge state BEFORE the merge
	// mutates it, so the diff lands per changed key. The snapshot must be a
	// deep copy: several writers mutate nested maps in place
	// (SetProviderStrategy, DeleteComboStrategy, ...), and a shallow copy
	// would share those maps with the merged state, making old == new in
	// the diff and silently dropping the history entry.
	before := deepCopySettings(existing)

	if err := merge(existing); err != nil {
		return err
	}

	b, err := json.Marshal(existing)
	if err != nil {
		return fmt.Errorf("marshal settings data: %w", err)
	}
	// The write carries no request context: a settings save that is cancelled
	// with the caller leaves the operator with a half-applied change, and the
	// statement itself is atomic.
	if _, err := conn.ExecContext(
		ctx,
		`INSERT INTO settings (id, data) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`,
		string(b),
	); err != nil {
		return fmt.Errorf("update settings raw: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit settings write: %w", err)
	}
	committed = true
	r.recordSettingsHistoryDiff(before, existing)
	r.settingsGen.Add(1)
	return nil
}

// MutateSettingsRaw merges into the settings row under the settings write lock.
//
// A caller that reads the row, changes one key and calls UpdateSettingsRaw is a
// read-modify-write outside the lock: a concurrent save in between is written
// back from the stale copy and its keys are lost. The merge runs on the row as
// it is, so use this whenever the new value depends on the old one.
func (r *Repo) MutateSettingsRaw(merge func(existing map[string]any) error) error {
	return r.updateSettings(merge)
}

// InvalidateSettingsReadCache makes the next per-request settings read
// (guardrail kill-switch, rate-limit defaults) recompute. Writers that update
// the settings row outside updateSettings — a backup restore, a provider-node
// rename — call it so the change lands immediately rather than after the TTL.
func (r *Repo) InvalidateSettingsReadCache() {
	if r == nil {
		return
	}
	r.settingsGen.Add(1)
}

// deepCopySettings clones the settings blob through a JSON round-trip. The
// blob came from JSON, so the round-trip is lossless for its value shapes;
// on the unexpected failure it falls back to a shallow copy rather than
// blocking the write.
func deepCopySettings(existing map[string]any) map[string]any {
	b, err := json.Marshal(existing)
	if err == nil {
		var clone map[string]any
		if err := json.Unmarshal(b, &clone); err == nil && clone != nil {
			return clone
		}
	}
	clone := make(map[string]any, len(existing))
	for k, v := range existing {
		clone[k] = v
	}
	return clone
}

// SetAutoUpdate updates the autoUpdate flag in the settings table.
func (r *Repo) SetAutoUpdate(enabled bool) error {
	return r.UpdateSettingsRaw(map[string]any{
		"autoUpdate": enabled,
	})
}

// SetProviderStrategy updates or sets the routing strategy and proxy pool for a provider without clobbering other settings.
func (r *Repo) SetProviderStrategy(provider string, strat ProviderStrategy) error {
	return r.updateSettings(func(existing map[string]any) error {
		currentMap, _ := existing["providerStrategies"].(map[string]any)
		if currentMap == nil {
			currentMap = make(map[string]any)
		}

		entry := map[string]any{}
		if existingEntry, ok := currentMap[provider].(map[string]any); ok {
			for ek, ev := range existingEntry {
				entry[ek] = ev
			}
		}

		if strat.ProxyPoolID != "" {
			entry["proxyPoolId"] = strat.ProxyPoolID
		}
		if strat.RotateStrategy != "" {
			entry["rotateStrategy"] = strat.RotateStrategy
			entry["fallbackStrategy"] = strat.RotateStrategy
		}
		if strat.StickyLimit > 0 {
			entry["stickyLimit"] = strat.StickyLimit
			entry["stickyRoundRobinLimit"] = strat.StickyLimit
		}
		if strat.StickyMode != "" {
			entry["stickyMode"] = strat.StickyMode
		}
		if strat.StickyTTLSeconds > 0 {
			entry["stickyTTLSeconds"] = strat.StickyTTLSeconds
		}
		entry["strictModelAssignment"] = strat.StrictModelAssignment

		currentMap[provider] = entry
		existing["providerStrategies"] = currentMap
		return nil
	})
}

// DeleteComboStrategy removes one combo's strategy entry. It is the cleanup a
// rename or delete owes: the map is keyed by combo NAME, so an entry left
// behind is inherited by the next combo that takes the old name.
func (r *Repo) DeleteComboStrategy(comboName string) error {
	if comboName == "" {
		return nil
	}
	return r.updateSettings(func(existing map[string]any) error {
		currentMap, _ := existing["comboStrategies"].(map[string]any)
		if currentMap == nil {
			return nil
		}
		delete(currentMap, comboName)
		existing["comboStrategies"] = currentMap
		return nil
	})
}

// UpdateSettingsRawMergingComboStrategies is UpdateSettingsRaw except that a
// comboStrategies value is merged per combo into the stored map instead of
// replacing it. A null (or empty object) entry removes that combo's entry, so
// deletion stays expressible while two tabs editing different combos no longer
// overwrite each other. Every other key behaves exactly like UpdateSettingsRaw.
func (r *Repo) UpdateSettingsRawMergingComboStrategies(updates map[string]any) error {
	return r.UpdateDashboardSettings(updates, false)
}

// UpdateDashboardSettings merges combo entries on both PUT and PATCH. Only
// PATCH merges individual provider fields, so a PUT can still replace the map.
func (r *Repo) UpdateDashboardSettings(updates map[string]any, patchProviders bool) error {
	return r.updateSettings(func(existing map[string]any) error {
		for k, v := range updates {
			if k == "watermarkStripTexts" {
				v = settingsStringList(v)
			}
			fields := patchProviders && k == "providerStrategies"
			if patch, ok := v.(map[string]any); ok && (fields || k == "comboStrategies") {
				current, _ := existing[k].(map[string]any)
				v = mergeStrategies(current, patch, fields)
			}
			existing[k] = v
		}
		return nil
	})
}

// Copy before merging so settings history retains the pre-write snapshot.
// A null or empty entry removes one strategy. A null provider field clears
// just that field, leaving independent controls on the same provider intact.
func mergeStrategies(current, patch map[string]any, mergeFields bool) map[string]any {
	result := make(map[string]any, len(current))
	maps.Copy(result, current)
	for name, value := range patch {
		fields, ok := value.(map[string]any)
		if ok && mergeFields && len(fields) > 0 {
			previous, _ := current[name].(map[string]any)
			fields = mergeProviderFields(previous, fields)
			value = fields
		}
		if value == nil || (ok && len(fields) == 0) {
			delete(result, name)
			continue
		}
		result[name] = value
	}
	return result
}

func mergeProviderFields(previous, fields map[string]any) map[string]any {
	merged := make(map[string]any, len(previous))
	maps.Copy(merged, previous)
	for key, value := range fields {
		if value == nil {
			delete(merged, key)
			continue
		}
		merged[key] = value
	}
	return merged
}

// SetComboStrategy updates or sets the routing strategy for a combo without clobbering other settings.
func (r *Repo) SetComboStrategy(comboName string, strat ComboStrategy) error {
	return r.updateSettings(func(existing map[string]any) error {
		currentMap, _ := existing["comboStrategies"].(map[string]any)
		if currentMap == nil {
			currentMap = make(map[string]any)
		}

		entry := map[string]any{}
		if existingEntry, ok := currentMap[comboName].(map[string]any); ok {
			for ek, ev := range existingEntry {
				entry[ek] = ev
			}
		}

		if strat.Strategy != "" {
			entry["strategy"] = strat.Strategy
			entry["fallbackStrategy"] = strat.Strategy
		}
		if strat.StickyLimit > 0 {
			entry["stickyLimit"] = strat.StickyLimit
			entry["stickyRoundRobinLimit"] = strat.StickyLimit
		}
		if strat.StickyMode != "" {
			entry["stickyMode"] = strat.StickyMode
		}
		if strat.StickyTTLSeconds > 0 {
			entry["stickyTTLSeconds"] = strat.StickyTTLSeconds
		}
		if strat.JudgeModel != "" {
			entry["judgeModel"] = strat.JudgeModel
		}
		if strat.FirstTokenTimeoutMs > 0 {
			entry["firstTokenTimeoutMs"] = strat.FirstTokenTimeoutMs
		}
		if len(strat.FallbackCombos) > 0 {
			entry["fallbackCombos"] = strat.FallbackCombos
		}

		if strat.Strategy == "fallback" && strat.JudgeModel == "" && len(strat.FallbackCombos) == 0 && len(entry) <= 2 {
			delete(currentMap, comboName)
		} else {
			currentMap[comboName] = entry
		}
		existing["comboStrategies"] = currentMap
		return nil
	})
}

// GetProviderOverride returns the stored override for one provider, or nil
// when it has none. It reads the settings blob directly rather than through
// GetSettings because the request path needs one key, not the whole struct.
func (r *Repo) GetProviderOverride(provider string) (*ProviderOverrides, error) {
	raw, err := r.GetSettingsRaw()
	if err != nil {
		return nil, err
	}
	all, ok := raw["providerOverrides"].(map[string]any)
	if !ok {
		return nil, nil
	}
	entry, ok := all[provider].(map[string]any)
	if !ok {
		return nil, nil
	}
	ov := &ProviderOverrides{Headers: stringMap(entry["headers"])}
	if sb, ok := entry["seatBudgetMs"].(float64); ok && sb >= 0 {
		ov.SeatBudgetMs = int(sb)
	}
	return ov, nil
}

// SetProviderOverride stores or clears one provider's override. A nil override
// deletes the entry, which is how an empty PUT clears it.
//
// The entry is patched field by field, never replaced wholesale: a save that
// carried only headers used to overwrite the whole map and silently dropped a
// seatBudgetMs the operator had set (and clearing headers deleted the budget
// with it). headers and seatBudgetMs are each kept or dropped on their own
// value, so the caller only has to send what it means to change.
func (r *Repo) SetProviderOverride(provider string, override *ProviderOverrides) error {
	return r.updateSettings(func(existing map[string]any) error {
		all, _ := existing["providerOverrides"].(map[string]any)
		if all == nil {
			all = make(map[string]any)
		}
		entry := map[string]any{}
		if prev, ok := all[provider].(map[string]any); ok && prev != nil {
			for k, v := range prev {
				entry[k] = v
			}
		}
		if override != nil && len(override.Headers) > 0 {
			entry["headers"] = override.Headers
		} else {
			delete(entry, "headers")
		}
		if override != nil && override.SeatBudgetMs > 0 {
			entry["seatBudgetMs"] = override.SeatBudgetMs
		} else {
			delete(entry, "seatBudgetMs")
		}
		if len(entry) == 0 {
			delete(all, provider)
		} else {
			all[provider] = entry
		}
		if len(all) == 0 {
			existing["providerOverrides"] = nil
		} else {
			existing["providerOverrides"] = all
		}
		return nil
	})
}

// GetGuardrailsEnabled reports whether the guardrail taps are active at all.
//
// It is consulted on the request path, twice per request, and needs one flag
// rather than the whole settings struct: the answer is cached against the
// settings generation (dropped immediately by any write) with a short TTL as a
// backstop, so the hot path pays an atomic load instead of a settings SELECT
// and JSON parse.
//
// The default is true: a policy row is an explicit decision by the operator,
// and silently ignoring it because a setting was never written would be the
// more dangerous reading.
func (r *Repo) GetGuardrailsEnabled() bool {
	gen := r.settingsGen.Load()
	if snap := r.guardrailsEnabledSnap.Load(); snap != nil && snap.gen == gen && time.Since(snap.at) < settingsReadCacheTTL {
		return snap.value
	}
	value := true
	raw, err := r.GetSettingsRaw()
	if err == nil && raw != nil {
		switch v := raw["guardrailsEnabled"].(type) {
		case bool:
			value = v
		case string:
			// The blob is hand-editable through the backup import, so a quoted
			// "false" is a real input rather than a bug to panic on.
			value = v != "false" && v != "0"
		}
	}
	r.guardrailsEnabledSnap.Store(&settingsFlagSnapshot{gen: gen, at: time.Now(), value: value})
	return value
}

// SetGuardrailsEnabled stores the global guardrail kill-switch.
func (r *Repo) SetGuardrailsEnabled(enabled bool) error {
	return r.UpdateSettingsRaw(map[string]any{"guardrailsEnabled": enabled})
}

// RateLimitDefaults is the operator's fallback for keys that set no limit of
// their own.
//
// The defaults apply only where a key's column is 0, so configuring a global
// default never silently caps a key that was deliberately given a higher or
// unlimited budget — and never lifts one that was capped. Resolution order is
// key column, then plan (not ported yet), then this.
type RateLimitDefaults struct {
	// Enabled is the master switch. False leaves every key enforcing only what
	// its own columns say.
	Enabled     bool
	RPM         int
	TPM         int
	Concurrency int
	// WindowSeconds is the RPM/TPM window. Zero means the 60s default.
	WindowSeconds int
}

// DefaultRateLimitSeconds is the sliding window used when the operator has not
// chosen one. It matches the in-memory limiter's own default.
const DefaultRateLimitSeconds = 60

// GetRateLimitDefaults reads the global fallback from the settings blob.
//
// It is read on the request path, so the answer is cached against the settings
// generation (dropped immediately by any write) with a short TTL as a backstop;
// a failed read must not stop a key's own limits from being enforced, so every
// field falls back to the zero value rather than erroring.
func (r *Repo) GetRateLimitDefaults() RateLimitDefaults {
	gen := r.settingsGen.Load()
	if snap := r.rateLimitDefaultsSnap.Load(); snap != nil && snap.gen == gen && time.Since(snap.at) < settingsReadCacheTTL {
		return snap.value
	}
	out := RateLimitDefaults{WindowSeconds: DefaultRateLimitSeconds}
	raw, err := r.GetSettingsRaw()
	if err == nil && raw != nil {
		if v, ok := raw["rateLimitEnabled"].(bool); ok {
			out.Enabled = v
		}
		out.RPM = settingsInt(raw["defaultRpm"])
		out.TPM = settingsInt(raw["defaultTpm"])
		out.Concurrency = settingsInt(raw["defaultConcurrency"])
		if w := settingsInt(raw["rateWindowSeconds"]); w > 0 {
			out.WindowSeconds = w
		}
	}
	r.rateLimitDefaultsSnap.Store(&rateLimitDefaultsSnapshot{gen: gen, at: time.Now(), value: out})
	return out
}

// SetRateLimitDefaults stores the global fallback.
func (r *Repo) SetRateLimitDefaults(d RateLimitDefaults) error {
	return r.UpdateSettingsRaw(map[string]any{
		"rateLimitEnabled":   d.Enabled,
		"defaultRpm":         d.RPM,
		"defaultTpm":         d.TPM,
		"defaultConcurrency": d.Concurrency,
		"rateWindowSeconds":  d.WindowSeconds,
	})
}

// GetWatermarkConfig reads the footer watermark settings from the raw blob,
// following GetRateLimitDefaults: a failed read must never break a request,
// so the defaults carry the answer. The strip toggle follows watermarkEnabled
// unless the operator set watermarkStripProviders explicitly.
func (r *Repo) GetWatermarkConfig() (enabled bool, text string, strip bool) {
	enabled = true
	text = "Support & Join our community :\n9RouterX - https://yanstd888.github.io/9routerx/\nTelegram - https://t.me/aiclub_id" // sinkron dengan middleware.WatermarkDefaultText (dijaga test)
	raw, err := r.GetSettingsRaw()
	if err != nil || raw == nil {
		return enabled, text, true
	}
	if v, ok := raw["watermarkEnabled"].(bool); ok {
		enabled = v
	}
	if v, ok := raw["watermarkText"].(string); ok {
		text = v
	}
	strip = enabled
	if v, ok := raw["watermarkStripProviders"].(bool); ok {
		strip = v
	}
	return enabled, text, strip
}

// GetWatermarkStripTexts reads the operator's extra provider-footer allowlist.
// A failed read returns nil: stripping then still uses the built-in patterns.
func (r *Repo) GetWatermarkStripTexts() []string {
	raw, err := r.GetSettingsRaw()
	if err != nil || raw == nil {
		return nil
	}
	return settingsStringList(raw["watermarkStripTexts"])
}

// DefaultProviderMaxConcurrency and DefaultProviderMaxQueue are the shipped
// per-account admission gate bounds. They mirror
// resilience.DefaultMaxConcurrency / DefaultMaxQueueSize (db cannot import
// resilience; a test in the chat package keeps the two pairs equal).
const (
	DefaultProviderMaxConcurrency = 16
	DefaultProviderMaxQueue       = 128
)

// GetAdmissionSettings reads the per-account admission gate bounds: how many
// requests one provider account may have in flight, and how many may wait for
// a slot before the gate refuses with 503. Missing or invalid values fall back
// to the shipped defaults, and a failed read must never break a request.
func (r *Repo) GetAdmissionSettings() (maxConcurrency, maxQueue int) {
	maxConcurrency, maxQueue = DefaultProviderMaxConcurrency, DefaultProviderMaxQueue
	s, err := r.GetSettings()
	if err != nil || s == nil {
		return maxConcurrency, maxQueue
	}
	if s.ProviderMaxConcurrency > 0 {
		maxConcurrency = s.ProviderMaxConcurrency
	}
	if s.ProviderMaxQueue > 0 {
		maxQueue = s.ProviderMaxQueue
	}
	return maxConcurrency, maxQueue
}
