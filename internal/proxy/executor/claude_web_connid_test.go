// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
)

// TestConnectionIDForClaudeWebNeverEchoesKey pins that the rate-limit and log
// identifier never carries the raw key: for claude-web the API key is the
// sessionKey cookie, so it must not appear in an id.
func TestConnectionIDForClaudeWebNeverEchoesKey(t *testing.T) {
	const secret = "sk-ant-sid01-testonly-0123456789abcdef"

	if got := connectionIDForClaudeWeb(&Request{ConnectionID: "conn-1", APIKey: secret}); got != "conn-1" {
		t.Errorf("with a connection id: got %q, want %q", got, "conn-1")
	}
	if got := connectionIDForClaudeWeb(&Request{}); got != "claude-web-anonymous" {
		t.Errorf("with neither id nor key: got %q, want %q", got, "claude-web-anonymous")
	}

	got := connectionIDForClaudeWeb(&Request{APIKey: secret})
	if got == secret || strings.Contains(got, secret) {
		t.Fatalf("identifier = %q, want no raw key in it", got)
	}
	if !strings.HasPrefix(got, "key-") {
		t.Errorf("identifier = %q, want the key- prefix", got)
	}
	if again := connectionIDForClaudeWeb(&Request{APIKey: secret}); again != got {
		t.Errorf("identifier not stable: %q then %q", got, again)
	}
	if other := connectionIDForClaudeWeb(&Request{APIKey: secret + "-other"}); other == got {
		t.Errorf("two different keys share identifier %q", got)
	}
}

// TestForwardClaudeWebTurnLogHidesKey runs a whole turn without a connection
// id and asserts the console log never carries the key.
func TestForwardClaudeWebTurnLogHidesKey(t *testing.T) {
	// The turn-complete entry is logged at INFO; pin the level so LOG_LEVEL
	// from the environment cannot hide it.
	prevLevel := log.GetLevel()
	log.SetLevel(log.LevelInfo)
	t.Cleanup(func() { log.SetLevel(prevLevel) })
	claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("data: {\"completion\":\"ok\"}\n\ndata: [DONE]\n\n"))
	})
	const secret = "sk-ant-sid01-testonly-0123456789abcdef"

	log.ClearConsoleLogs()
	rec := httptest.NewRecorder()
	req := &Request{
		Ctx:      t.Context(),
		Body:     []byte(`{"messages":[{"role":"user","content":"hi"}],"stream":false}`),
		APIKey:   secret,
		ConnData: map[string]any{"sessionKey": secret},
	}
	connID := connectionIDForClaudeWeb(req)
	claudeWebRate.Reset(connID)
	t.Cleanup(func() { claudeWebRate.Reset(connID) })

	if err := ForwardClaudeWeb(rec, req); err != nil {
		t.Fatalf("forward: %v", err)
	}

	entries := log.ConsoleEntries()
	if len(entries) == 0 {
		t.Fatal("no log entries captured; the turn-complete log is missing")
	}
	for _, e := range entries {
		if strings.Contains(e.Line, secret) {
			t.Errorf("log line leaks the key: %s", e.Line)
		}
	}
}
