// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"testing"
	"time"
)

// Complaint 7: GET /api/combos carries per-member health (status, last
// error, when, cooldown until) instead of a bare member list.
func TestComboMemberHealth(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	data := `{"testStatus":"error","lastError":{"message":"429 quota","timestamp":"2027-01-01T00:00:00Z"},"modelLock_gemini-helium-medium":"` + until.Format(time.RFC3339) + `"}`
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt)
		 VALUES ('c-ag', 'antigravity', 'oauth', 'ag', 1, ?, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`, data); err != nil {
		t.Fatal(err)
	}
	h := &DashboardHandler{Repo: repo}
	health := h.comboMemberHealth(
		[]string{"ag/gemini-helium-medium", "combo-other", "nope/model-x"},
		map[string]bool{"combo-other": true},
	)
	if len(health) != 3 {
		t.Fatalf("health = %+v", health)
	}
	if health[0].Status != "cooldown" || health[0].Until != until.Format(time.RFC3339) || health[0].LastError != "429 quota" || health[0].LastAt == "" {
		t.Errorf("locked member health = %+v", health[0])
	}
	if health[1].Status != "nested-combo" {
		t.Errorf("nested member = %+v", health[1])
	}
	if health[2].Status != "no-connection" {
		t.Errorf("orphan member = %+v", health[2])
	}
}

// Hermes finding 1: members addressing a custom node by its registered
// prefix (sy/model) must resolve to the node row ID connections are stored
// under, not read as no-connection while usage proves they serve.
func TestComboMemberHealthNodePrefixAlias(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	nodeID := "openai-compatible-chat-662767b5-761a-4a12-a526-130a9ad1215d"
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt)
		 VALUES (?, 'openai-compatible', 'Synthetic', '{"prefix":"sy","baseUrl":"https://api.synthetic.new/v1"}', '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`, nodeID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt)
		 VALUES ('c-sy', ?, 'apikey', 'sy', 1, '{}', '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`, nodeID); err != nil {
		t.Fatal(err)
	}
	h := &DashboardHandler{Repo: repo}
	health := h.comboMemberHealth([]string{"sy/hf:deepseek-ai/DeepSeek-V4.1-Flash-1214"}, nil)
	if len(health) != 1 || health[0].Status != "ok" || health[0].Provider != nodeID {
		t.Errorf("node-prefix member health = %+v, want ok under %s", health, nodeID)
	}
}
