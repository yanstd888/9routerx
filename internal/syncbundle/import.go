// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
// Bundle import: decrypt (plaintext only on explicit opt-in), validate, and
// upsert every section through the repo's own setters.
//
// Idempotency is the contract: every section upserts by its natural key, so
// importing the same bundle twice lands the same state and reports zeros in
// the created columns the second time. Nothing is deleted and nothing is
// merged away — a section the bundle does not carry, or a row the bundle does
// not name, stays exactly as the target install has it. That is what makes
// this a config sync and not a restore: internal/backup already owns the
// wipe-and-replace flavour.
package syncbundle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/models"
)

// SectionCount is one section's import outcome. Skipped counts entries too
// malformed to apply (a missing id), so a report always sums to what the
// bundle carried.
type SectionCount struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

// ImportReport is what Import returns for the CLI to print.
type ImportReport struct {
	SettingsKeys int          `json:"settingsKeys"`
	Teams        SectionCount `json:"teams"`
	APIKeys      SectionCount `json:"apiKeys"`
	Connections  SectionCount `json:"connections"`
	Combos       SectionCount `json:"combos"`
	Webhooks     SectionCount `json:"webhookTargets"`
}

// String renders the report as the CLI's one-line-per-section summary.
func (r ImportReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "settings keys applied: %d\n", r.SettingsKeys)
	fmt.Fprintf(&b, "api keys:              %d created, %d updated, %d skipped (key values are masked; re-provision the secrets)\n",
		r.APIKeys.Created, r.APIKeys.Updated, r.APIKeys.Skipped)
	fmt.Fprintf(&b, "connections:           %d created, %d updated, %d skipped\n",
		r.Connections.Created, r.Connections.Updated, r.Connections.Skipped)
	fmt.Fprintf(&b, "combos:                %d created, %d updated, %d skipped\n",
		r.Combos.Created, r.Combos.Updated, r.Combos.Skipped)
	fmt.Fprintf(&b, "teams:                 %d created, %d updated, %d skipped\n",
		r.Teams.Created, r.Teams.Updated, r.Teams.Skipped)
	fmt.Fprintf(&b, "webhook targets:       %d created, %d updated, %d skipped",
		r.Webhooks.Created, r.Webhooks.Updated, r.Webhooks.Skipped)
	return b.String()
}

// AllowPlaintextBundleEnv is the explicit opt-in for importing a legacy
// unencrypted bundle. Export already refuses to write plaintext; accepting
// it on import by default would let any file an operator is handed install
// provider credentials and settings with no authenticity at all.
const AllowPlaintextBundleEnv = "9ROUTERX_ALLOW_PLAINTEXT_BUNDLE"

// Import parses blob (decrypting it when it carries the encrypted prefix),
// validates the schema version, and applies every section it carries.
// A plaintext bundle is refused unless AllowPlaintextBundleEnv=1.
func Import(repo *db.Repo, blob []byte) (ImportReport, error) {
	if repo == nil {
		return ImportReport{}, fmt.Errorf("syncbundle.Import: nil repo")
	}
	plain := blob
	if hasEncryptedPrefix(blob) {
		var err error
		if plain, err = Decrypt(blob); err != nil {
			return ImportReport{}, fmt.Errorf("syncbundle.Import: %w", err)
		}
	} else if os.Getenv(AllowPlaintextBundleEnv) != "1" {
		return ImportReport{}, fmt.Errorf("syncbundle.Import: refusing plaintext bundle; export an encrypted bundle or set %s=1 to import a legacy plaintext file", AllowPlaintextBundleEnv)
	}

	var bundle Bundle
	if err := json.Unmarshal(plain, &bundle); err != nil {
		return ImportReport{}, fmt.Errorf("syncbundle.Import: parse bundle: %w", err)
	}
	if bundle.Version != BundleVersion {
		return ImportReport{}, fmt.Errorf("syncbundle.Import: unsupported bundle version %d (want %d)", bundle.Version, BundleVersion)
	}
	if bundle.Gateway != "" && bundle.Gateway != Gateway {
		return ImportReport{}, fmt.Errorf("syncbundle.Import: bundle is from %q, not %q", bundle.Gateway, Gateway)
	}

	report := ImportReport{}
	if len(bundle.Settings) > 0 {
		// The bundle is authored elsewhere, so it must not install an auth
		// secret: Export strips these keys and the dashboard writer refuses
		// them, and a bundle carrying one would otherwise replace the
		// dashboard password hash or the signing secrets.
		stripSecretSettings(bundle.Settings)
		// UpdateSettingsRaw merges under the repo's write lock, so keys the
		// bundle does not carry (including the auth secrets it must never
		// carry) keep their live values — the stripped password does not
		// reset the dashboard's auth.
		if err := repo.UpdateSettingsRaw(bundle.Settings); err != nil {
			return report, fmt.Errorf("syncbundle.Import: settings: %w", err)
		}
		report.SettingsKeys = len(bundle.Settings)
	}

	if err := importTeams(repo, bundle.Teams, &report.Teams); err != nil {
		return report, err
	}
	if err := importAPIKeys(repo, bundle.APIKeys, &report.APIKeys); err != nil {
		return report, err
	}
	if err := importConnections(repo, bundle.Conns, &report.Connections); err != nil {
		return report, err
	}
	if err := importCombos(repo, bundle.Combos, &report.Combos); err != nil {
		return report, err
	}
	if err := importWebhooks(repo, bundle.Webhooks, &report.Webhooks); err != nil {
		return report, err
	}
	return report, nil
}

// importTeams applies the teams first: API key billing attribution below
// points at these ids.
func importTeams(repo *db.Repo, teams []db.Team, count *SectionCount) error {
	// Batch load ALL existing teams once so the per-team path never hits the
	// DB. A single GetTeamsByIDs call populates teamMap, making this O(1)
	// per team instead of O(N).
	ids := make([]string, 0, len(teams))
	for _, team := range teams {
		if team.ID != "" {
			ids = append(ids, team.ID)
		}
	}
	teamMap, err := repo.GetTeamsByIDs(ids)
	if err != nil {
		return fmt.Errorf("syncbundle.Import: teams batch load: %w", err)
	}

	for _, team := range teams {
		if team.ID == "" {
			count.Skipped++
			continue
		}
		existing, ok := teamMap[team.ID]
		if !ok {
			if err := repo.CreateTeam(team); err != nil {
				return fmt.Errorf("syncbundle.Import: team %s: %w", team.ID, err)
			}
			count.Created++
			// A bundle can repeat an id: keep the cache in step with the row
			// just written so the next entry updates it instead of inserting
			// a duplicate primary key.
			teamMap[team.ID] = team
		} else {
			if err := repo.UpdateTeam(team); err != nil {
				return fmt.Errorf("syncbundle.Import: team %s: %w", team.ID, err)
			}
			count.Updated++
		}
		// UpdateTeam does not touch status — archiving is its own operation.
		// Only archive when the live row is not there yet, so re-importing
		// does not restamp archived_at and drift the state it claims to keep.
		if team.Status == db.TeamStatusArchived && existing.Status != db.TeamStatusArchived {
			if err := repo.ArchiveTeam(team.ID); err != nil {
				return fmt.Errorf("syncbundle.Import: team %s: archive: %w", team.ID, err)
			}
		}
	}
	return nil
}

// importAPIKeys upserts key metadata. A key the target does not have is
// created with an unusable placeholder value: the bundle deliberately carries
// no key material, so the row exists so its limits, expiry and plan survive
// the move, and the operator pastes the real secret on the target. Re-import
// of an existing row only touches metadata, never the live key value.
func importAPIKeys(repo *db.Repo, keys []KeyMeta, count *SectionCount) error {
	// Batch check which key IDs exist in one query instead of per-key SELECTs.
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		if k.ID != "" {
			ids = append(ids, k.ID)
		}
	}
	existingIDs, err := repo.APIKeyIDsExist(ids)
	if err != nil {
		return fmt.Errorf("syncbundle.Import: api key ids batch check: %w", err)
	}

	for _, k := range keys {
		if k.ID == "" {
			count.Skipped++
			continue
		}
		if !existingIDs[k.ID] {
			// The bundle carries no key material, and a row created from a
			// placeholder would be a credential derived from public metadata:
			// anyone holding the bundle knows the id. Policy that cannot be
			// restored without a secret is not restored; the operator creates
			// the key on this instance instead.
			count.Skipped++
			continue
		}
		count.Updated++

		// A bundle is a snapshot, not an authority over the live key. Restoring
		// its policy verbatim would re-enable a key revoked since the export,
		// extend an expiry, and widen a tightened IP whitelist, permission set
		// or limit. Those columns stay as the live row has them; only the
		// descriptive metadata below is applied.
		if k.Name != nil {
			if err := repo.SetApiKeyName(k.ID, *k.Name); err != nil {
				return fmt.Errorf("syncbundle.Import: api key %s: name: %w", k.ID, err)
			}
		}
		if err := repo.SetApiKeySystemPrompt(k.ID, k.SystemPrompt); err != nil {
			return fmt.Errorf("syncbundle.Import: api key %s: system prompt: %w", k.ID, err)
		}
		if err := repo.SetApiKeyBillingTeam(k.ID, k.BillingTeamID); err != nil {
			return fmt.Errorf("syncbundle.Import: api key %s: billing team: %w", k.ID, err)
		}
	}
	return nil
}

// importConnections re-creates each connection through the create path that
// seals on write, so credentials land in the target's sealed columns under
// its own master key. An existing row gets the payload replaced in place —
// the dashboard's own overwrite path — keeping its rotation position.
//
// Batch-loads ALL connections once via ListProviderConnections so the
// per-connection loop never hits the DB. Eliminates the O(N) SELECT queries
// that used to dominate import time for large bundles.
func importConnections(repo *db.Repo, conns []ConnectionMeta, count *SectionCount) error {
	all, err := repo.ListProviderConnections(context.Background(), nil, false)
	if err != nil {
		return fmt.Errorf("syncbundle.Import: connections: %w", err)
	}
	existingByID := make(map[string]*models.ProviderConnection, len(all))
	for _, c := range all {
		if c != nil {
			existingByID[c.ID] = c
		}
	}

	for _, c := range conns {
		if c.ID == "" || c.Provider == "" {
			count.Skipped++
			continue
		}
		existing := existingByID[c.ID]
		if existing == nil {
			if err := repo.CreateProviderConnectionFull(c.ID, c.Provider, c.AuthType, c.Name, &c.Priority, c.Data); err != nil {
				return fmt.Errorf("syncbundle.Import: connection %s: create: %w", c.ID, err)
			}
			count.Created++
		} else {
			if err := repo.ReplaceProviderConnectionPayloadFromBundle(c.ID, c.Provider, c.AuthType, c.Name, c.Data); err != nil {
				return fmt.Errorf("syncbundle.Import: connection %s: update: %w", c.ID, err)
			}
			count.Updated++
		}
		// Neither create path takes isActive, and no setter exists for it —
		// a disabled connection must not come back enabled just because the
		// bundle said so on the create path too.
		if c.IsActive == 0 {
			if err := setConnectionInactive(repo, c.ID); err != nil {
				return fmt.Errorf("syncbundle.Import: connection %s: %w", c.ID, err)
			}
		}
	}
	return nil
}

// importCombos upserts by id. The routing strategy is not on the combo row:
// it travels in the bundle's settings (comboStrategies), which Import applies
// before this. Smart match rules travel only when the source combo had them,
// so a rule-less combo never clears rules the target operator added by hand.
func importCombos(repo *db.Repo, combos []models.Combo, count *SectionCount) error {
	// Batch load ALL combos once so the per-combo path never hits the DB.
	// This eliminates the O(N) SELECT queries that used to dominate import time
	// for large bundles. A single GetCombos call populates comboMap, and all
	// subsequent lookups are in-memory, making this O(1) per combo instead of O(N).
	all, err := repo.GetCombos()
	if err != nil {
		return fmt.Errorf("syncbundle.Import: combos: %w", err)
	}
	comboMap := make(map[string]*models.Combo, len(all))
	for _, c := range all {
		if c != nil {
			comboMap[c.ID] = c
		}
	}

	for _, c := range combos {
		if c.ID == "" || c.Name == "" {
			count.Skipped++
			continue
		}
		existing := comboMap[c.ID]
		if existing == nil {
			if err := repo.CreateCombo(c.ID, c.Name, derefString(c.Kind), c.Models, c.Strategy); err != nil {
				return fmt.Errorf("syncbundle.Import: combo %s: create: %w", c.ID, err)
			}
			count.Created++
		} else {
			if err := repo.UpdateCombo(c.ID, c.Name, derefString(c.Kind), c.Models, c.Strategy); err != nil {
				return fmt.Errorf("syncbundle.Import: combo %s: update: %w", c.ID, err)
			}
			count.Updated++
		}
		if c.MatchRules != "" && c.MatchRules != "[]" {
			if err := repo.SetComboRules(context.Background(), c.ID, c.MatchRules); err != nil {
				return fmt.Errorf("syncbundle.Import: combo %s: rules: %w", c.ID, err)
			}
		}
	}
	return nil
}

// importWebhooks leans on SaveWebhookTarget's native upsert.
//
// Batch-loads ALL webhook targets once via ListWebhookTargets so the
// per-target loop never hits the DB. Eliminates the O(N) SELECT queries
// that used to dominate import time for large bundles.
func importWebhooks(repo *db.Repo, targets []db.WebhookTarget, count *SectionCount) error {
	ctx := context.Background()
	all, err := repo.ListWebhookTargets(ctx)
	if err != nil {
		return fmt.Errorf("syncbundle.Import: webhook targets: %w", err)
	}
	existingByID := make(map[string]db.WebhookTarget, len(all))
	for _, t := range all {
		existingByID[t.ID] = t
	}

	for _, t := range targets {
		if t.ID == "" {
			count.Skipped++
			continue
		}
		if _, exists := existingByID[t.ID]; !exists {
			count.Created++
		} else {
			count.Updated++
		}
		if err := repo.SaveWebhookTarget(ctx, t); err != nil {
			return fmt.Errorf("syncbundle.Import: webhook target %s: %w", t.ID, err)
		}
	}
	return nil
}

// apiKeyExists probes the apiKeys table by id. There is no exported
// by-id getter (the read paths key on the key value or its hash), and the
// probe is one indexed point query.
func apiKeyExists(repo *db.Repo, id string) (bool, error) {
	var one int
	err := repo.RawDB().QueryRowContext(context.Background(), `SELECT 1 FROM apiKeys WHERE id = ? LIMIT 1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// setConnectionInactive applies a bundle's disabled flag. One guarded UPDATE
// on two literal columns, mirroring SetConnectionSealed's style: the repo has
// no exported active toggle, and adding one to internal/db for a single
// importer would put a second write path on a hot table.
func setConnectionInactive(repo *db.Repo, id string) error {
	_, err := repo.RawDB().ExecContext(context.Background(),
		`UPDATE providerConnections SET isActive = 0, updatedAt = ? WHERE id = ?`,
		nowUTC(), id)
	if err != nil {
		return err
	}
	return nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// hasEncryptedPrefix reports whether the blob claims to be ciphertext.
func hasEncryptedPrefix(blob []byte) bool {
	return strings.HasPrefix(string(blob), encryptedPrefix)
}
