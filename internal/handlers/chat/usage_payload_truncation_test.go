// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/translator"
)

func TestExtractMessagesForLogging_FullPayload(t *testing.T) {
	long := strings.Repeat("a", constants.MaxMessageContentLen+100)
	messages := make([]translator.OpenAIMessage, constants.MaxLoggedMessages+5)
	for i := range messages {
		messages[i] = translator.OpenAIMessage{Role: "user", Content: long}
	}

	full := extractMessagesForLogging(messages, true)
	if len(full) != len(messages) {
		t.Fatalf("full payload kept %d messages, want %d", len(full), len(messages))
	}
	if full[0]["content"] != long {
		t.Errorf("full payload content length = %d, want %d", len(full[0]["content"]), len(long))
	}

	truncated := extractMessagesForLogging(messages, false)
	if len(truncated) != constants.MaxLoggedMessages {
		t.Fatalf("truncated payload kept %d messages, want %d", len(truncated), constants.MaxLoggedMessages)
	}
	wantTruncated := long[:constants.MaxMessageContentLen] + "..."
	if truncated[0]["content"] != wantTruncated {
		t.Errorf("truncated payload content length = %d, want %d", len(truncated[0]["content"]), len(wantTruncated))
	}
}

func TestExtractMessagesForLogging_FullPayloadScrubsInvalidUTF8(t *testing.T) {
	msgs := extractMessagesForLogging([]translator.OpenAIMessage{
		{Role: "user", Content: "ok\xe2\x82"},
	}, true)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0]["content"] != "ok" {
		t.Errorf("content = %q, want invalid bytes scrubbed to %q", msgs[0]["content"], "ok")
	}
	if _, err := json.Marshal(map[string]any{"messages": msgs}); err != nil {
		t.Errorf("marshal full payload: %v", err)
	}
}

func TestBoundResponseContent(t *testing.T) {
	long := strings.Repeat("r", constants.MaxResponseContentLen+100)
	tests := []struct {
		name string
		in   string
		full bool
		want string
	}{
		{"off keeps short content", "short", false, "short"},
		{"off truncates long content", long, false, long[:constants.MaxResponseContentLen] + "...[truncated]"},
		{"on keeps long content", long, true, long},
		{"on scrubs invalid utf8", "ok\xe2\x82", true, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := boundResponseContent(tt.in, tt.full); got != tt.want {
				t.Errorf("boundResponseContent() length = %d, want %d", len(got), len(tt.want))
			}
		})
	}
}

// TestEstimateCompletionTokensIgnoresPayloadTruncationSetting pins the
// CodeRabbit fix: the no-usage fallback estimates from the bounded view, so
// the debug setting that keeps the full payload cannot inflate the estimate
// (and the cost derived from it).
func TestEstimateCompletionTokensIgnoresPayloadTruncationSetting(t *testing.T) {
	long := strings.Repeat("r", constants.MaxResponseContentLen+1000)

	off := estimateCompletionTokens(boundResponseContent(long, false))
	on := estimateCompletionTokens(boundResponseContent(long, true))
	if on != off {
		t.Errorf("estimate with truncation disabled = %d, want %d (identical to enabled)", on, off)
	}
	if full := CountValueChars(long) / 4; on >= full {
		t.Errorf("estimate = %d, want it bounded below the full-payload estimate %d", on, full)
	}
}

func TestRequestDetailPolicy(t *testing.T) {
	t.Run("nil repo keeps logging with truncation", func(t *testing.T) {
		logDetail, full := requestDetailPolicy(nil, false)
		if !logDetail || full {
			t.Fatalf("policy(nil) = (%v, %v), want (true, false)", logDetail, full)
		}
	})

	t.Run("missing settings row keeps logging with truncation", func(t *testing.T) {
		database, cleanup := setupChatTestDB(t)
		defer cleanup()
		repo := db.NewRepo(database)
		logDetail, full := requestDetailPolicy(repo, false)
		if !logDetail || full {
			t.Fatalf("policy(default) = (%v, %v), want (true, false)", logDetail, full)
		}
	})

	tests := []struct {
		name     string
		mode     string
		isError  bool
		wantLog  bool
		wantFull bool
	}{
		{"off suppresses rows", "off", false, false, true},
		{"errors_only suppresses success", "errors_only", false, false, true},
		{"errors_only keeps errors", "errors_only", true, true, true},
		{"full keeps success with full payload", "full", false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			if err := repo.UpdateSettingsRaw(map[string]any{
				"observabilityMode":        tt.mode,
				"disablePayloadTruncation": true,
			}); err != nil {
				t.Fatalf("UpdateSettingsRaw: %v", err)
			}
			logDetail, full := requestDetailPolicy(repo, tt.isError)
			if logDetail != tt.wantLog || full != tt.wantFull {
				t.Errorf("policy = (%v, %v), want (%v, %v)", logDetail, full, tt.wantLog, tt.wantFull)
			}
		})
	}
}

func TestLogUsage_DisablePayloadTruncation(t *testing.T) {
	longMessage := strings.Repeat("m", constants.MaxMessageContentLen+100)
	longResponse := strings.Repeat("r", constants.MaxResponseContentLen+100)

	for _, disable := range []bool{false, true} {
		name := "truncated"
		if disable {
			name = "full"
		}
		t.Run(name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			if err := repo.UpdateSettingsRaw(map[string]any{"disablePayloadTruncation": disable}); err != nil {
				t.Fatalf("UpdateSettingsRaw: %v", err)
			}
			h := NewChatHandler(repo)
			metrics := &streamMetrics{}
			_, _ = metrics.ResponseBuf.Write([]byte(longResponse))
			body := buildRequestBody([]translator.OpenAIMessage{{Role: "user", Content: longMessage}})
			h.LogUsage(context.Background(), &UsageLogInfo{
				Provider: "test-provider", Model: "test-model", ConnectionID: "conn-payload",
			}, &translator.OpenAIUsage{PromptTokens: 10, CompletionTokens: 5}, 50, body, metrics)

			stored := readLatestRequestDetail(t, database)
			wantMessage := longMessage
			wantResponse := longResponse
			if !disable {
				wantMessage = longMessage[:constants.MaxMessageContentLen] + "..."
				wantResponse = longResponse[:constants.MaxResponseContentLen] + "...[truncated]"
			}
			if len(stored.Request.Messages) != 1 || stored.Request.Messages[0]["content"] != wantMessage {
				t.Errorf("stored message = %q, want %q", stored.Request.Messages, wantMessage)
			}
			if stored.Response.Content != wantResponse {
				t.Errorf("stored response length = %d, want %d", len(stored.Response.Content), len(wantResponse))
			}
		})
	}
}

func TestLogFailure_DisablePayloadTruncation(t *testing.T) {
	longMessage := strings.Repeat("m", constants.MaxMessageContentLen+100)
	longResponse := strings.Repeat("r", constants.MaxResponseContentLen+100)

	for _, disable := range []bool{false, true} {
		name := "truncated"
		if disable {
			name = "full"
		}
		t.Run(name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			if err := repo.UpdateSettingsRaw(map[string]any{"disablePayloadTruncation": disable}); err != nil {
				t.Fatalf("UpdateSettingsRaw: %v", err)
			}
			h := NewChatHandler(repo)
			metrics := &streamMetrics{}
			_, _ = metrics.ResponseBuf.Write([]byte(longResponse))
			body := buildRequestBody([]translator.OpenAIMessage{{Role: "user", Content: longMessage}})
			h.LogFailure(context.Background(), &UsageLogInfo{
				Provider: "test-provider", Model: "test-model", ConnectionID: "conn-payload",
			}, &translator.OpenAIUsage{PromptTokens: 10, CompletionTokens: 5},
				&upstreamError{StatusCode: http.StatusInternalServerError, Body: []byte(`{"error":{"message":"boom"}}`)},
				50, body, metrics)

			stored := readLatestRequestDetail(t, database)
			wantMessage := longMessage
			wantResponse := longResponse
			if !disable {
				wantMessage = longMessage[:constants.MaxMessageContentLen] + "..."
				wantResponse = longResponse[:constants.MaxResponseContentLen] + "...[truncated]"
			}
			if len(stored.Request.Messages) != 1 || stored.Request.Messages[0]["content"] != wantMessage {
				t.Errorf("stored message = %q, want %q", stored.Request.Messages, wantMessage)
			}
			if stored.Response.Content != wantResponse {
				t.Errorf("stored response length = %d, want %d", len(stored.Response.Content), len(wantResponse))
			}
		})
	}
}

type storedRequestDetail struct {
	Request struct {
		Messages []map[string]string `json:"messages"`
	} `json:"request"`
	Response struct {
		Content string `json:"content"`
	} `json:"response"`
}

func readLatestRequestDetail(t *testing.T, database *sql.DB) storedRequestDetail {
	t.Helper()
	var raw string
	if err := database.QueryRow(`SELECT data FROM requestDetails ORDER BY rowid DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatalf("read request detail: %v", err)
	}
	var stored storedRequestDetail
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatalf("unmarshal request detail: %v", err)
	}
	return stored
}
