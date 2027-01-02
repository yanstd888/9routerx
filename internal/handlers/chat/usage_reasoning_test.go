// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package chat

import (
	"context"
	json "encoding/json/v2"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/translator"
)

// TestUsageHistoryStoresReasoningTokens covers the stored token JSON: the
// usageHistory row is what the dashboard bills and charts from, so a reasoning
// turn whose reasoning_tokens were missing there read as far cheaper than it
// actually was — even though the same count was already billed and written
// into requestDetails.
func TestUsageHistoryStoresReasoningTokens(t *testing.T) {
	tests := []struct {
		name       string
		usage      translator.OpenAIUsage
		wantReason int
		wantCache  int
	}{
		{
			name: "reasoning and cache reported",
			usage: translator.OpenAIUsage{
				PromptTokens:            25421,
				CompletionTokens:        120,
				CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 65},
			},
			wantReason: 65,
		},
		{
			name: "reasoning only",
			usage: translator.OpenAIUsage{
				PromptTokens:            100,
				CompletionTokens:        40,
				CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 32},
			},
			wantReason: 32,
		},
		{
			name: "cache read still stored",
			usage: translator.OpenAIUsage{
				PromptTokens:             900,
				CompletionTokens:         10,
				CachedTokens:             800,
				CacheCreationInputTokens: 50,
			},
			wantCache: 800,
		},
		{
			name: "no reasoning reported stores zero",
			usage: translator.OpenAIUsage{
				PromptTokens:     80,
				CompletionTokens: 12,
			},
			wantReason: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			h := NewChatHandler(db.NewRepo(database))

			usage := tt.usage
			info := &UsageLogInfo{
				Provider:     "test-provider",
				Model:        "test-model",
				ConnectionID: "conn-reasoning-tokens",
			}
			h.LogUsage(context.Background(), info, &usage, 120, []byte(`{"messages":[{"role":"user","content":"test"}]}`), nil)

			var tokensJSON string
			err := database.QueryRow(`
				SELECT tokens FROM usageHistory
				WHERE connectionId = 'conn-reasoning-tokens'
				ORDER BY rowid DESC LIMIT 1
			`).Scan(&tokensJSON)
			if err != nil {
				t.Fatalf("query usageHistory: %v", err)
			}

			var stored map[string]any
			if err := json.Unmarshal([]byte(tokensJSON), &stored); err != nil {
				t.Fatalf("unmarshal stored tokens: %v (got %q)", err, tokensJSON)
			}

			// The key must be present even at zero: an absent key reads as
			// unknown, which the dashboard treats differently from a real zero.
			if _, ok := stored["reasoning_tokens"]; !ok {
				t.Errorf("stored tokens missing reasoning_tokens: %s", tokensJSON)
			}
			assertStoredInt(t, stored, "reasoning_tokens", tt.wantReason)
			assertStoredInt(t, stored, "cached_tokens", tt.wantCache)
			assertStoredInt(t, stored, "prompt_tokens", usage.PromptTokens)
			assertStoredInt(t, stored, "completion_tokens", usage.CompletionTokens)
		})
	}
}

func assertStoredInt(t *testing.T, stored map[string]any, key string, want int) {
	t.Helper()
	got, ok := stored[key].(float64)
	if !ok {
		t.Errorf("stored[%q] is not a number: %v", key, stored[key])
		return
	}
	if int(got) != want {
		t.Errorf("stored[%q] = %d, want %d", key, int(got), want)
	}
}

// TestLogUsageClampsNegativeUpstreamTokens pins that an upstream's negative
// counters never reach the cost formula or the ledger: the response body is
// untrusted, and a negative completion count subtracts from the turn's cost and
// from the key's totals.
func TestLogUsageClampsNegativeUpstreamTokens(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	h := NewChatHandler(db.NewRepo(database))

	usage := translator.OpenAIUsage{
		PromptTokens:             -10,
		CompletionTokens:         -5,
		CacheCreationInputTokens: -7,
		CompletionTokensDetails:  &translator.CompletionTokensDetails{ReasoningTokens: -3},
	}
	info := &UsageLogInfo{Provider: "test-provider", Model: "test-model", ConnectionID: "conn-negative"}
	h.LogUsage(context.Background(), info, &usage, 120, []byte(`{"messages":[{"role":"user","content":"test"}]}`), nil)

	var tokensJSON string
	if err := database.QueryRow(`
		SELECT tokens FROM usageHistory
		WHERE connectionId = 'conn-negative'
		ORDER BY rowid DESC LIMIT 1
	`).Scan(&tokensJSON); err != nil {
		t.Fatalf("query usageHistory: %v", err)
	}

	var stored map[string]any
	if err := json.Unmarshal([]byte(tokensJSON), &stored); err != nil {
		t.Fatalf("unmarshal stored tokens: %v (got %q)", err, tokensJSON)
	}
	for _, key := range []string{
		"prompt_tokens", "completion_tokens", "total_tokens",
		"cached_tokens", "cache_creation_input_tokens", "reasoning_tokens",
	} {
		v, _ := stored[key].(float64)
		if v < 0 {
			t.Errorf("stored %s = %v, want >= 0", key, v)
		}
	}
}

// TestLogUsageTotalIncludesReasoning pins aggregate accounting after the
// Responses fix: CompletionTokens excludes reasoning for pricing, but the
// stored total (TPM settlement, fair-share, ledger) must still count it.
// An all-reasoning turn reports zero visible completion, which is
// authoritative and must not be replaced by a response-buffer estimate.
func TestLogUsageTotalIncludesReasoning(t *testing.T) {
	tests := []struct {
		name           string
		usage          translator.OpenAIUsage
		chatPayload    string
		respContent    string
		wantCompletion int
		wantTotal      int
	}{
		{
			name: "total includes reasoning",
			usage: translator.OpenAIUsage{
				PromptTokens:            100,
				CompletionTokens:        55,
				CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 65},
			},
			wantCompletion: 55,
			wantTotal:      220,
		},
		{
			name:           "chat-shaped payload is normalized once",
			chatPayload:    `{"usage":{"prompt_tokens":100,"completion_tokens":100,"completion_tokens_details":{"reasoning_tokens":40}}}`,
			wantCompletion: 60,
			wantTotal:      200,
		},
		{
			name: "all reasoning keeps zero completion",
			usage: translator.OpenAIUsage{
				PromptTokens:            100,
				CompletionTokens:        0,
				CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 40},
			},
			respContent:    "some buffered response text that would estimate above zero",
			wantCompletion: 0,
			wantTotal:      140,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			h := NewChatHandler(db.NewRepo(database))
			usage := tt.usage
			if tt.chatPayload != "" {
				parsed := translator.ParseResponseUsage([]byte(tt.chatPayload))
				if parsed == nil {
					t.Fatalf("ParseResponseUsage(%s) = nil", tt.chatPayload)
				}
				usage = *parsed
			}
			var metrics *streamMetrics
			if tt.respContent != "" {
				metrics = &streamMetrics{}
				_, _ = metrics.ResponseBuf.Write([]byte(tt.respContent))
			}
			h.LogUsage(context.Background(), &UsageLogInfo{
				Provider: "test-provider", Model: "test-model", ConnectionID: "conn-total-reasoning",
			}, &usage, 120, []byte(`{"messages":[{"role":"user","content":"test"}]}`), metrics)

			var tokensJSON string
			if err := database.QueryRow(`
				SELECT tokens FROM usageHistory
				WHERE connectionId = 'conn-total-reasoning'
				ORDER BY rowid DESC LIMIT 1
			`).Scan(&tokensJSON); err != nil {
				t.Fatalf("query usageHistory: %v", err)
			}
			var stored map[string]any
			if err := json.Unmarshal([]byte(tokensJSON), &stored); err != nil {
				t.Fatalf("unmarshal stored tokens: %v", err)
			}
			assertStoredInt(t, stored, "completion_tokens", tt.wantCompletion)
			assertStoredInt(t, stored, "total_tokens", tt.wantTotal)
			// Quota/budget readers sum the promptTokens+completionTokens
			// columns, so the stored completion column must carry reasoning
			// too or those readers under-count the turn.
			var colPrompt, colCompletion int
			if err := database.QueryRow(`
				SELECT promptTokens, completionTokens FROM usageHistory
				WHERE connectionId = 'conn-total-reasoning'
				ORDER BY rowid DESC LIMIT 1
			`).Scan(&colPrompt, &colCompletion); err != nil {
				t.Fatalf("query usageHistory columns: %v", err)
			}
			if colPrompt+colCompletion != tt.wantTotal {
				t.Errorf("ledger columns prompt+completion = %d, want total %d", colPrompt+colCompletion, tt.wantTotal)
			}
		})
	}
}
