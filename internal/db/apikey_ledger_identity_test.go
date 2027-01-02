// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/models"
)

// Two distinct short custom keys can share the reduced display mask
// (sk-a***od). Ledger attribution must not: rows written under each key's
// kid identity count only for that key, in both the quota reader and the
// budget reader, while historical rows written under the pre-#888 legacy
// mask spelling still count for their key.
func TestLedgerIdentitySeparatesCollidingMasks(t *testing.T) {
	repo := openEphemeralSchemaDB(t)

	keyA := "sk-a12345678od" // 14 runes, mask sk-a***od
	keyB := "sk-a87654321od" // same reduced mask
	if handlerutil.MaskAPIKey(keyA) != handlerutil.MaskAPIKey(keyB) {
		t.Fatalf("fixture keys must collide: %q vs %q",
			handlerutil.MaskAPIKey(keyA), handlerutil.MaskAPIKey(keyB))
	}
	if err := repo.CreateApiKey("ka", keyA, "a", "m"); err != nil {
		t.Fatalf("CreateApiKey A: %v", err)
	}
	if err := repo.CreateApiKey("kb", keyB, "b", "m"); err != nil {
		t.Fatalf("CreateApiKey B: %v", err)
	}

	insert := func(clientKey string, tokens int, cost float64) {
		t.Helper()
		if _, err := repo.db.Exec(
			`INSERT INTO usageHistory (timestamp, provider, model, apiKey, clientKey, endpoint, promptTokens, completionTokens, cost, status, tokens)
			 VALUES ('2026-07-18T00:00:00Z', 'openai', 'gpt-4o', 'sk-provider', ?, '/v1/chat/completions', ?, 0, ?, 'success', ?)`,
			clientKey, tokens, cost, tokens); err != nil {
			t.Fatalf("insert usage %q: %v", clientKey, err)
		}
	}
	insert("kid:ka", 100, 1.0)                           // new identity, key A
	insert("kid:kb", 7, 0.5)                             // new identity, key B
	insert(handlerutil.LegacyMaskAPIKey(keyA), 10, 0.25) // historical spelling, key A
	insert(handlerutil.LegacyMaskAPIKey(keyB), 1, 0.125) // historical spelling, key B

	usedA, err := repo.GetApiKeyTokenUsageByID(t.Context(), "ka")
	if err != nil || usedA != 110 {
		t.Errorf("quota A = %d, %v; want 110 (kid 100 + legacy 10, none of B)", usedA, err)
	}
	usedB, err := repo.GetApiKeyTokenUsageByID(t.Context(), "kb")
	if err != nil || usedB != 8 {
		t.Errorf("quota B = %d, %v; want 8 (kid 7 + legacy 1, none of A)", usedB, err)
	}

	keys, err := repo.GetApiKeys()
	if err != nil {
		t.Fatalf("GetApiKeys: %v", err)
	}
	batched, err := repo.GetApiKeyTokenUsageForKeys(t.Context(), keys)
	if err != nil {
		t.Fatalf("GetApiKeyTokenUsageForKeys: %v", err)
	}
	if batched["ka"] != 110 || batched["kb"] != 8 {
		t.Errorf("batched = %v, want ka=110 kb=8", batched)
	}

	spendA, err := repo.SpendForKeySince(t.Context(), "kid:ka", "")
	if err != nil || spendA.Tokens != 110 {
		t.Errorf("budget A = %+v, %v; want 110 tokens", spendA, err)
	}
	spendB, err := repo.SpendForKeySince(t.Context(), "kid:kb", "")
	if err != nil || spendB.Tokens != 8 {
		t.Errorf("budget B = %+v, %v; want 8 tokens", spendB, err)
	}
}

// A stored pre-#888 8+4 display mask can disclose a 9–12 rune key whole.
// DisplayMask must reduce it to the short-key bullet reveal, never return
// it verbatim; a bullet display already stored passes through, and the
// ledger identity is unaffected either way.
func TestDisplayMaskRedactsLegacyStoredMask(t *testing.T) {
	short := "sk-123456789" // 12 runes; old 8+4 mask covers it whole
	legacy := handlerutil.LegacyMaskAPIKey(short)
	row := &models.APIKey{ID: "k1", KeyDisplay: &legacy}
	got := DisplayMask(row)
	if strings.Contains(got, "*") || !strings.Contains(got, "•") {
		t.Errorf("DisplayMask(legacy %q) = %q, want bullet form", legacy, got)
	}
	revealed := strings.ReplaceAll(got, "•", "")
	if len(revealed) >= len(short) {
		t.Errorf("DisplayMask = %q reveals %q, want a reduced reveal", got, revealed)
	}
	if LedgerKeyID(row) != "kid:k1" {
		t.Errorf("LedgerKeyID = %q, want kid:k1", LedgerKeyID(row))
	}

	bullet := "sk-a••••••••od"
	row.KeyDisplay = &bullet
	if got := DisplayMask(row); got != bullet {
		t.Errorf("DisplayMask(bullet) = %q, want unchanged %q", got, bullet)
	}

	// An imported display column holding a raw secret is re-masked.
	raw := "sk-imported-secret-0001"
	row.KeyDisplay = &raw
	if got := DisplayMask(row); strings.Contains(got, "imported-secret") {
		t.Errorf("DisplayMask(raw display) = %q, want re-masked", got)
	}
}

// A hash-only row stores only the bullet display; historical usage rows
// recorded under the reduced MaskAPIKey spelling must still count. The
// bullet count encodes the plaintext length, so for a 13–23 rune key the
// reduced mask is reconstructed exactly from the display.
func TestHashOnlyRowMatchesReducedMaskHistory(t *testing.T) {
	repo := openEphemeralSchemaDB(t)

	plaintext := "sk-ledger-prune" // 15 runes, reduced mask sk-l***ne
	display := "sk-l" + strings.Repeat("•", 7) + "rune"
	if _, err := repo.db.Exec(
		`INSERT INTO apiKeys (id, key, keyDisplay, name, machineId, isActive, createdAt)
		 VALUES ('kh', ?, ?, 'h', 'm', 1, '2026-07-18T00:00:00Z')`,
		hashedKeyPrefix+"verifier", display); err != nil {
		t.Fatalf("insert hash-only key: %v", err)
	}
	if _, err := repo.db.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, apiKey, clientKey, endpoint, promptTokens, completionTokens, cost, status, tokens)
		 VALUES ('2026-07-18T00:00:00Z', 'openai', 'gpt-4o', 'sk-provider', ?, '/v1/chat/completions', 200, 0, 0.01, 'success', 200)`,
		handlerutil.MaskAPIKey(plaintext)); err != nil {
		t.Fatalf("insert usage: %v", err)
	}

	used, err := repo.GetApiKeyTokenUsageByID(t.Context(), "kh")
	if err != nil || used != 200 {
		t.Errorf("quota = %d, %v; want 200 from reduced-mask history", used, err)
	}
	keys, err := repo.GetApiKeys()
	if err != nil {
		t.Fatalf("GetApiKeys: %v", err)
	}
	batched, err := repo.GetApiKeyTokenUsageForKeys(t.Context(), keys)
	if err != nil || batched["kh"] != 200 {
		t.Errorf("batched = %v, %v; want kh=200", batched, err)
	}
}
