// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package log

import (
	"bytes"
	"context"
	json "encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestMaskSecret(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"short", "***"},
		{"sk-proj-1234567890", "sk-p...7890"},
		{"12345678", "***"},
		{"123456789", "1234...6789"},
	}

	for _, tt := range tests {
		got := MaskSecret(tt.input)
		if got != tt.want {
			t.Errorf("MaskSecret(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// An error value in kv must not break the JSON stream: encoding/json/v2
// cannot marshal most error types, so the logger stringifies them.
func TestJSONLogOutputWithErrorValue(t *testing.T) {
	SetJSONFormat(true)
	defer SetJSONFormat(false)

	var buf bytes.Buffer
	log.SetOutput(&buf)

	Error("test", "boom", "error", errors.New("database is closed"))

	output := strings.TrimSpace(buf.String())
	if !strings.Contains(output, `"error":"database is closed"`) {
		t.Errorf("expected stringified error in output, got: %s", output)
	}
	// The stdlib logger prefixes its own timestamp; parse from the JSON object.
	line := output[strings.IndexByte(output, '{'):]
	var parsed map[string]any
	if err := json.Unmarshal([]byte(line), &parsed); err != nil {
		t.Errorf("log line is not valid JSON: %v (%s)", err, line)
	}
}

func TestJSONLogOutput(t *testing.T) {
	SetJSONFormat(true)
	defer SetJSONFormat(false)

	var buf bytes.Buffer
	log.SetOutput(&buf)

	ctx := context.WithValue(context.Background(), RequestIDKey, "req_test123")
	InfoCtx(ctx, "test", "hello JSON log", "key", "value")

	output := buf.String()
	if !strings.Contains(output, `"tag":"test"`) {
		t.Errorf("expected tag JSON in output, got: %s", output)
	}
	if !strings.Contains(output, `"req_id":"req_test123"`) {
		t.Errorf("expected req_id JSON in output, got: %s", output)
	}
}
