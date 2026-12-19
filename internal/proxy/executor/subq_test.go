// 9RouterX — SubQ Savant executor quirk tests.
package executor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/providers"
)

func TestNormalizeSubqBody(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    map[string]any // nil means body must pass through unchanged
		changed bool
	}{
		{
			name:    "temperature other than 1 is dropped",
			body:    `{"model":"subq-savant-1.4","temperature":0.2,"messages":[]}`,
			want:    map[string]any{"model": "subq-savant-1.4"},
			changed: true,
		},
		{
			name:    "temperature 1 survives",
			body:    `{"model":"subq-savant-1.4","temperature":1,"messages":[]}`,
			changed: false,
		},
		{
			name:    "no temperature, valid effort survives",
			body:    `{"model":"subq-savant-1.4","reasoning_effort":"max","messages":[]}`,
			changed: false,
		},
		{
			name:    "medium effort maps to high",
			body:    `{"model":"subq-savant-1.4","reasoning_effort":"medium","messages":[]}`,
			want:    map[string]any{"reasoning_effort": "high"},
			changed: true,
		},
		{
			name:    "none effort maps to low (reasoning cannot be disabled)",
			body:    `{"model":"subq-savant-1.4","reasoning_effort":"none","messages":[]}`,
			want:    map[string]any{"reasoning_effort": "low"},
			changed: true,
		},
		{
			name:    "xhigh effort maps to max",
			body:    `{"model":"subq-savant-1.4","reasoning_effort":"xhigh","messages":[]}`,
			want:    map[string]any{"reasoning_effort": "max"},
			changed: true,
		},
		{
			name:    "unknown effort is dropped for the upstream default",
			body:    `{"model":"subq-savant-1.4","reasoning_effort":"turbo","messages":[]}`,
			want:    map[string]any{"model": "subq-savant-1.4"},
			changed: true,
		},
		{
			name:    "non-object body passes through",
			body:    `not json`,
			changed: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, changed := normalizeSubqBody([]byte(tt.body))
			if changed != tt.changed {
				t.Fatalf("changed = %v, want %v (out %s)", changed, tt.changed, out)
			}
			if !tt.changed {
				if string(out) != tt.body {
					t.Errorf("unchanged body rewritten: %s", out)
				}
				return
			}
			var got map[string]any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("decode out: %v", err)
			}
			for key, want := range tt.want {
				if got[key] != want {
					t.Errorf("%s = %v, want %v (out %s)", key, got[key], want, out)
				}
			}
			if _, ok := got["temperature"]; ok && tt.want["temperature"] == nil {
				t.Errorf("temperature survived: %s", out)
			}
		})
	}
}

// A rewrite must not round large integers elsewhere in the body.
func TestNormalizeSubqBodyPreservesLargeIntegers(t *testing.T) {
	body := `{"model":"subq-savant-1.4","temperature":0,"messages":[{"role":"user","content":"x"}],"metadata":{"span_id":9007199254740993}}`
	out, changed := normalizeSubqBody([]byte(body))
	if !changed {
		t.Fatal("temperature 0 was not dropped")
	}
	if !strings.Contains(string(out), `"span_id":9007199254740993`) {
		t.Errorf("large integer rounded or re-encoded: %s", out)
	}
}

func TestForwardSubQSendsBearerAndNormalizedBody(t *testing.T) {
	var path, auth string
	var rawBody []byte
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		rawBody, _ = io.ReadAll(r.Body)
		if err := json.Unmarshal(rawBody, &body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"subq-savant-1.4","choices":[{"index":0,"message":{"role":"assistant","content":"subq-ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	req := &Request{
		Ctx:      context.Background(),
		APIKey:   "sk-subq-test",
		Client:   server.Client(),
		Provider: "subq",
		Body:     []byte(`{"model":"subq-savant-1.4","temperature":0.7,"reasoning_effort":"medium","messages":[{"role":"user","content":"hi"}],"span_id":9007199254740993}`),
		Config: &providers.ProviderConfig{
			BaseURL:    server.URL + "/v1/chat/completions",
			AuthHeader: "Authorization",
			AuthScheme: "bearer",
			Format:     providers.FormatOpenAI,
		},
	}
	rec := httptest.NewRecorder()
	if err := ForwardSubQ(rec, req); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if path != "/v1/chat/completions" {
		t.Errorf("path = %q", path)
	}
	if auth != "Bearer sk-subq-test" {
		t.Errorf("authorization = %q", auth)
	}
	if _, ok := body["temperature"]; ok {
		t.Errorf("temperature reached upstream: %v", body)
	}
	if got := body["reasoning_effort"]; got != "high" {
		t.Errorf("reasoning_effort = %v, want high", got)
	}
	if !strings.Contains(string(rawBody), `"span_id":9007199254740993`) {
		t.Errorf("large integer rounded before upstream: %s", rawBody)
	}
	if !strings.Contains(rec.Body.String(), "subq-ok") {
		t.Errorf("response body = %s", rec.Body.String())
	}
}
