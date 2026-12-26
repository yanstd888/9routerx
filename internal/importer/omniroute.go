// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
//
// Package importer brings the OmniRoute source database (provider
// connections) into the 9RouterX gateway database and can reduce the combo
// list to one named combo when asked.
package importer

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/google/uuid"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/vault"
)

// sourceConnection mirrors one provider_connections row of the OmniRoute
// source database (snake_case columns).
type sourceConnection struct {
	ID           string
	Provider     string
	AuthType     string
	Name         string
	ApiKey       string
	AccessToken  string
	RefreshToken string
	IdToken      string
	IsActive     int
}

// ReadActiveConnections opens the OmniRoute source database and returns the
// rows with is_active = 1. The source file is only ever read.
func ReadActiveConnections(path string) ([]sourceConnection, error) {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	rows, err := conn.QueryContext(context.Background(), `SELECT id, provider, auth_type, name,
		COALESCE(api_key, ''), COALESCE(access_token, ''), COALESCE(refresh_token, ''),
		COALESCE(id_token, ''), is_active
		FROM provider_connections WHERE is_active = 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []sourceConnection
	for rows.Next() {
		var c sourceConnection
		if err := rows.Scan(&c.ID, &c.Provider, &c.AuthType, &c.Name,
			&c.ApiKey, &c.AccessToken, &c.RefreshToken, &c.IdToken, &c.IsActive); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// connectionTargetID maps a source connection id onto the target id. The
// import keeps the id.
func connectionTargetID(id string) string { return id }

// ImportOptions configures ImportConnections.
type ImportOptions struct {
	SourcePath   string
	TargetDBPath string
	Confirm      bool
	BackupDir    string
}

// ImportResult counts the import outcome.
type ImportResult struct {
	SourceActive int
	Imported     int
	Skipped      int
	WouldImport  int
}

// ImportConnections reads the active OmniRoute connections and, when
// Confirm is set, imports the ones the target database does not already
// carry. Existing ids are skipped; without Confirm the missing ones are
// only counted as would-import.
func ImportConnections(ctx context.Context, opts ImportOptions) (ImportResult, error) {
	var res ImportResult
	rows, err := ReadActiveConnections(opts.SourcePath)
	if err != nil {
		return res, err
	}
	res.SourceActive = len(rows)

	conn, err := db.OpenDatabase(opts.TargetDBPath)
	if err != nil {
		return res, err
	}
	defer func() { _ = conn.Close() }()
	repo := db.NewRepo(conn)
	repo.SetVault(vault.NewFromEnv())

	existing := make(map[string]bool)
	if err := func() error {
		qr, err := repo.RawDB().QueryContext(context.Background(), `SELECT id FROM providerConnections`)
		if err != nil {
			return err
		}
		defer func() { _ = qr.Close() }()
		for qr.Next() {
			var id string
			if err := qr.Scan(&id); err != nil {
				return err
			}
			existing[id] = true
		}
		return qr.Err()
	}(); err != nil {
		return res, err
	}

	if opts.Confirm {
		if err := backupSQLiteFile(opts.TargetDBPath, opts.BackupDir, "pre-omniroute-connections-"); err != nil {
			return res, err
		}
	}
	for _, row := range rows {
		targetID := connectionTargetID(row.ID)
		if existing[targetID] {
			res.Skipped++
			continue
		}
		if !opts.Confirm {
			res.WouldImport++
			continue
		}
		if err := importSourceConnection(repo, row); err != nil {
			return res, err
		}
		res.Imported++
	}
	return res, nil
}

// importSourceConnection creates the target connection for one source row.
// Api-key rows go through CreateProviderConnection, which seals the key;
// oauth rows get a data payload built from their tokens.
func importSourceConnection(repo *db.Repo, row sourceConnection) error {
	targetID := connectionTargetID(row.ID)
	if row.AuthType == "apikey" {
		return repo.CreateProviderConnection(targetID, row.Provider, row.AuthType, row.Name, row.ApiKey)
	}
	data := map[string]any{}
	if row.AccessToken != "" {
		data["accessToken"] = row.AccessToken
	}
	if row.RefreshToken != "" {
		data["refreshToken"] = row.RefreshToken
	}
	if row.IdToken != "" {
		data["idToken"] = row.IdToken
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return repo.CreateProviderConnectionFull(targetID, row.Provider, row.AuthType, row.Name, nil, string(encoded))
}

// ComboOptions configures KeepOnlyCombo.
type ComboOptions struct {
	// KeepName is the combo to keep (and create when missing). Required.
	KeepName string
	// Strategy is the routing strategy written to a combo that has to be
	// created. Empty defaults to "intelligence" (rank the model list by the
	// model intelligence table at request time).
	Strategy  string
	Confirm   bool
	BackupDir string
}

// KeepOnlyComboResult counts the operation outcome.
type KeepOnlyComboResult struct {
	Kept    int
	Created int
	Removed int
}

// KeepOnlyCombo reduces the combo list to opts.KeepName: every other combo is
// removed (after a backup when Confirm is set), and the named combo is created
// with the intelligence-ranked model list when missing.
func KeepOnlyCombo(ctx context.Context, repo *db.Repo, opts ComboOptions) (KeepOnlyComboResult, error) {
	var res KeepOnlyComboResult
	if strings.TrimSpace(opts.KeepName) == "" {
		return res, fmt.Errorf("importer.KeepOnlyCombo: KeepName is required")
	}
	combos, err := repo.GetCombos()
	if err != nil {
		return res, err
	}
	hasTarget := false
	var otherIDs []string
	var otherNames []string
	for _, c := range combos {
		if c.Name == opts.KeepName {
			hasTarget = true
		} else {
			otherIDs = append(otherIDs, c.ID)
			otherNames = append(otherNames, c.Name)
		}
	}
	res.Kept = 0
	if hasTarget {
		res.Kept = 1
	}
	res.Removed = len(otherIDs)
	if !hasTarget {
		res.Created = 1
	}
	if !opts.Confirm {
		return res, nil
	}
	dbPath, err := dbFilePath(repo)
	if err != nil {
		return res, err
	}
	if err := backupSQLiteFile(dbPath, opts.BackupDir, "pre-omniroute-combos-"); err != nil {
		return res, err
	}
	for _, id := range otherIDs {
		if err := repo.DeleteCombo(id); err != nil {
			return res, err
		}
	}
	// The combo strategy map is keyed by combo NAME, so a removed combo's
	// entry would be inherited by the next combo that takes that name.
	for _, name := range otherNames {
		if err := repo.DeleteComboStrategy(name); err != nil {
			return res, err
		}
	}
	if !hasTarget {
		ids := providers.RankedModelIDs()
		encoded, err := json.Marshal(ids)
		if err != nil {
			return res, err
		}
		id := uuid.New().String()
		if err := repo.CreateCombo(id, opts.KeepName, "chat", string(encoded), ""); err != nil {
			return res, err
		}
		strategy := opts.Strategy
		if strategy == "" {
			strategy = "intelligence"
		}
		if err := repo.SetComboStrategy(opts.KeepName, db.ComboStrategy{Strategy: strategy}); err != nil {
			return res, err
		}
	}
	return res, nil
}

// dbFilePath finds the SQLite file behind a repo via PRAGMA database_list.
func dbFilePath(repo *db.Repo) (string, error) {
	row := repo.RawDB().QueryRowContext(context.Background(), `PRAGMA database_list`)
	var seq sql.NullInt64
	var name sql.NullString
	var file sql.NullString
	if err := row.Scan(&seq, &name, &file); err != nil {
		return "", err
	}
	if !file.Valid || file.String == "" {
		return "", fmt.Errorf("repo database has no file path")
	}
	return file.String, nil
}

// backupSQLiteFile copies the SQLite file into dir under a name matching
// prefix + "*.sqlite".
func backupSQLiteFile(src, dir, prefix string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := os.ReadFile(src) //#nosec G304 -- src is the operator-supplied source database path
	if err != nil {
		return err
	}
	name := prefix + fmt.Sprintf("%d.sqlite", time.Now().UnixNano())
	return os.WriteFile(filepath.Join(dir, name), data, 0o600) //#nosec G703 -- dir is operator-supplied, name is generated
}
