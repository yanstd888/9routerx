// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package modelhealth

import (
	json "encoding/json/v2"
	"fmt"
	"strings"

	"github.com/yanstd888/9routerx/internal/db"
)

// RepoStore adapts the dashboard repository to the loop's Store interface.
//
// It exists so the loop package does not import the db package: the loop is
// the part worth testing without a database, and the KV scope names stay in
// one place rather than being spelled at every call site.
type RepoStore struct {
	Repo *db.Repo
}

// GetKV reads one key of one scope, returning "" when absent.
func (s RepoStore) GetKV(scope, key string) (string, error) {
	all, err := s.Repo.GetKVScope(scope)
	if err != nil {
		return "", err
	}
	return all[key], nil
}

// SetKV writes one key of one scope.
func (s RepoStore) SetKV(scope, key, value string) error {
	return s.Repo.SetKV(scope, key, value)
}

// DisabledModels returns the current disabled list for one provider.
//
// A missing row is an empty list. A malformed row is an error, not an empty
// list: callers do read-modify-write (disable/enable then save), so reporting
// it as empty would persist nil plus one entry and silently drop every other
// disabled model.
func (s RepoStore) DisabledModels(provider string) ([]string, error) {
	raw, err := s.GetKV("disabledModels", provider)
	if err != nil {
		return nil, err
	}
	return decodeDisabledModels(raw)
}

// decodeDisabledModels parses a stored disabled list. Empty is nil, and a
// malformed value is returned as an error so a read-modify-write caller aborts
// instead of overwriting the other entries.
func decodeDisabledModels(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("decode disabled models: %w", err)
	}
	return ids, nil
}

// SaveDisabledModels writes the disabled list for one provider.
func (s RepoStore) SaveDisabledModels(provider string, ids []string) error {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return s.Repo.SetKV("disabledModels", provider, string(encoded))
}
