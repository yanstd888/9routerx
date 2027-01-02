// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/translator"
	"github.com/yanstd888/9routerx/internal/usagetracker"
)

func TestLogFailure_DifferentiatesCanceledFromError(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	handler := NewChatHandler(repo)

	// Case 1: Client canceled (context.Canceled)
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	infoCancel := &UsageLogInfo{Provider: "openai", Model: "gpt-4o", Endpoint: "/v1/chat/completions", ConnectionID: "c1"}
	handler.LogFailure(
		ctxCancel,
		infoCancel,
		&translator.OpenAIUsage{PromptTokens: 10},
		&upstreamError{StatusCode: http.StatusBadGateway, Body: []byte(`{"error":{"message":"context canceled"}}`)},
		100,
		[]byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`),
		nil,
	)

	time.Sleep(5 * time.Millisecond)

	// Case 2: Upstream error (500)
	infoErr := &UsageLogInfo{Provider: "openai", Model: "gpt-4o", Endpoint: "/v1/chat/completions", ConnectionID: "c1"}
	handler.LogFailure(
		context.Background(),
		infoErr,
		&translator.OpenAIUsage{PromptTokens: 10},
		&upstreamError{StatusCode: http.StatusInternalServerError, Body: []byte(`{"error":{"message":"internal error"}}`)},
		250,
		[]byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`),
		nil,
	)

	// Allow background writer to flush
	time.Sleep(100 * time.Millisecond)

	// Verify in tracker recent ring
	recent := usagetracker.GetTracker().GetRecent()
	if len(recent) < 2 {
		t.Fatalf("expected at least 2 recent requests in tracker ring, got %d", len(recent))
	}

	foundError := false
	foundCanceled := false
	for _, r := range recent {
		if r.Status == "error" {
			foundError = true
		}
		if r.Status == "canceled" {
			foundCanceled = true
		}
	}

	if !foundError {
		t.Errorf("expected error status recorded in recent requests, got: %+v", recent)
	}
	if !foundCanceled {
		t.Errorf("expected canceled status recorded in recent requests, got: %+v", recent)
	}

	// Verify failure recorded in requestDetails for diagnostics
	var errorDetailsCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM requestDetails WHERE status = 'error'`).Scan(&errorDetailsCount); err != nil {
		t.Fatalf("count error in requestDetails: %v", err)
	}
	if errorDetailsCount < 2 {
		t.Errorf("expected at least 2 diagnostic rows in requestDetails, got %d", errorDetailsCount)
	}

	// F-17: a failed attempt that consumed upstream tokens IS recorded in
	// usageHistory (operator visibility), but never as billed spend: cost 0,
	// status "error", and no client attribution so the client's budget is not
	// charged. A successful row or any cost here would mean failures leaked
	// into the billed ledger.
	var usageHistoryCount, successRows, attributedRows int
	var totalCost float64
	if err := database.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END), 0), COALESCE(SUM(cost), 0) FROM usageHistory`).Scan(&usageHistoryCount, &successRows, &totalCost); err != nil {
		t.Fatalf("count usageHistory: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM usageHistory WHERE COALESCE(clientKey, '') != ''`).Scan(&attributedRows); err != nil {
		t.Fatalf("count attributed usageHistory: %v", err)
	}
	if successRows != 0 {
		t.Errorf("usageHistory success rows = %d, want 0: failures must not be logged as billed spend", successRows)
	}
	if totalCost != 0 {
		t.Errorf("usageHistory total cost = %v, want 0: failed attempts must not bill", totalCost)
	}
	if attributedRows != 0 {
		t.Errorf("usageHistory client-attributed rows = %d, want 0: failed attempts must not charge a client budget", attributedRows)
	}
	if usageHistoryCount != 2 {
		t.Errorf("usageHistory rows = %d, want 2 error-status rows carrying the captured tokens (F-17)", usageHistoryCount)
	}
}

func TestLogFailure_ReasoningIncludedInLedgerTotals(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	handler := NewChatHandler(db.NewRepo(database))

	handler.LogFailure(
		context.Background(),
		&UsageLogInfo{Provider: "openai", Model: "gpt-4o", Endpoint: "/v1/chat/completions", ConnectionID: "c1"},
		&translator.OpenAIUsage{
			PromptTokens:            10,
			CompletionTokens:        100,
			CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 40},
		},
		errors.New("upstream read failed"),
		100,
		nil,
		nil,
	)
	time.Sleep(100 * time.Millisecond)

	var prompt, completion int
	var tokens string
	if err := database.QueryRow(`SELECT promptTokens, completionTokens, tokens FROM usageHistory LIMIT 1`).Scan(&prompt, &completion, &tokens); err != nil {
		t.Fatalf("read usageHistory: %v", err)
	}
	if prompt != 10 || completion != 140 {
		t.Fatalf("ledger columns = (%d, %d), want (10, 140): completion column must include reasoning", prompt, completion)
	}
	for _, want := range []string{`"completion_tokens":100`, `"reasoning_tokens":40`, `"total_tokens":150`} {
		if !strings.Contains(tokens, want) {
			t.Errorf("tokens JSON %s missing %s", tokens, want)
		}
	}
}
