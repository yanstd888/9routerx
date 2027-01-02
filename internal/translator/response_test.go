// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import (
	json "encoding/json/v2"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// --- extractReasoningText ---

func TestExtractReasoningText(t *testing.T) {
	tests := []struct {
		name     string
		delta    OpenAIDelta
		expected string
	}{
		{"reasoning_content takes priority", OpenAIDelta{ReasoningContent: "think", Reasoning: "old"}, "think"},
		{"reasoning fallback", OpenAIDelta{Reasoning: "think"}, "think"},
		{"empty", OpenAIDelta{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractReasoningText(tt.delta)
			if got != tt.expected {
				t.Errorf("got %q, want %q", got, tt.expected)
			}
		})
	}
}

// --- formatSSE ---

func TestFormatSSE(t *testing.T) {
	event := map[string]any{
		"type": "content_block_delta",
		"delta": map[string]any{
			"type": "text_delta",
			"text": "hello",
		},
	}
	got := formatSSE(event)
	if !strings.HasPrefix(got, "event: content_block_delta\ndata: ") || !strings.HasSuffix(got, "\n\n") {
		t.Fatalf("formatSSE bad frame: %q", got)
	}
	dataStr := strings.TrimSuffix(strings.TrimPrefix(got, "event: content_block_delta\ndata: "), "\n\n")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(dataStr), &parsed); err != nil {
		t.Fatalf("formatSSE data not valid JSON: %v", err)
	}
	if parsed["type"] != "content_block_delta" {
		t.Errorf("type mismatch: %v", parsed["type"])
	}
	delta, ok := parsed["delta"].(map[string]any)
	if !ok || delta["type"] != "text_delta" || delta["text"] != "hello" {
		t.Errorf("delta mismatch: %v", parsed["delta"])
	}
}

// --- TranslateOpenAIToClaudeStream edge cases ---

func TestTranslateOpenAIToClaudeStream_EdgeCases(t *testing.T) {
	resetStreamStateForTests(t)
	t.Run("empty input returns nil", func(t *testing.T) {
		out, err := TranslateOpenAIToClaudeStream([]byte(""))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != nil {
			t.Errorf("expected nil, got %s", out)
		}
	})

	t.Run("whitespace only returns nil", func(t *testing.T) {
		out, err := TranslateOpenAIToClaudeStream([]byte("  \n  "))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != nil {
			t.Errorf("expected nil, got %s", out)
		}
	})

	t.Run("raw JSON without data: prefix", func(t *testing.T) {
		chunk := []byte(`{"id":"raw-json","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"raw"},"finish_reason":null}]}`)
		out, err := TranslateOpenAIToClaudeStream(chunk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(out), "event: message_start") {
			t.Errorf("expected message_start, got: %s", out)
		}
	})

	t.Run("malformed JSON returns error", func(t *testing.T) {
		_, err := TranslateOpenAIToClaudeStream([]byte(`data: {invalid}`))
		if err == nil {
			t.Error("expected error for malformed JSON, got nil")
		}
	})

	t.Run("zero choices with no existing state returns nil", func(t *testing.T) {
		// Use a unique ID that hasn't started a session
		chunk := []byte(`{"id":"fresh-zero","model":"gpt-4o","choices":[]}`)
		out, err := TranslateOpenAIToClaudeStream(chunk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// Zero-choice sidecar (e.g. OpenCode inference-cost) must not bootstrap a message
		if out != nil {
			t.Errorf("expected nil for zero-choice with no state, got: %s", out)
		}
	})

	t.Run("post-finish zero-choice cost chunk does not emit message_start", func(t *testing.T) {
		id := "opencode-cost"
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"` + id + `","model":"deepseek","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`))
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"` + id + `","model":"deepseek","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
		// OpenCode trailing sidecar after finish: empty choices
		out, err := TranslateOpenAIToClaudeStream([]byte(`{"choices":[],"x-opencode-type":"inference-cost","normalizedUsage":{"inputTokens":84,"outputTokens":92}}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != nil {
			t.Errorf("expected nil for post-finish cost chunk, got: %s", out)
		}
	})

	t.Run("no delta content or reasoning returns nil", func(t *testing.T) {
		chunk := []byte(`{"id":"empty-delta","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`)
		out, err := TranslateOpenAIToClaudeStream(chunk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(out), "event: message_start") {
			t.Errorf("expected message_start, got: %s", out)
		}
	})

	t.Run("stop reason — length", func(t *testing.T) {
		const key = "stop-length"
		defer ClearStreamState(key)
		out := streamClaude(t, key,
			`{"id":"`+key+`","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
			`{"id":"`+key+`","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
			// No usage chunk followed the finish, so the terminal is deferred
			// to the [DONE] flush.
			"[DONE]",
		)
		if !strings.Contains(string(out), `"stop_reason":"max_tokens"`) {
			t.Errorf("expected max_tokens, got: %s", out)
		}
	})

	t.Run("stop reason — stop", func(t *testing.T) {
		const key = "stop-stop"
		defer ClearStreamState(key)
		out := streamClaude(t, key,
			`{"id":"`+key+`","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`,
			`{"id":"`+key+`","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			"[DONE]",
		)
		if !strings.Contains(string(out), `"stop_reason":"end_turn"`) {
			t.Errorf("expected end_turn, got: %s", out)
		}
	})

	t.Run("proxy_ tool name prefix stripped on start", func(t *testing.T) {
		out1, err := TranslateOpenAIToClaudeStream([]byte(`{"id":"strip-proxy","model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"proxy_Read"}}]},"finish_reason":null}]}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(out1), `"name":"Read"`) {
			t.Errorf("expected stripped name 'Read' in content_block_start, got: %s", out1)
		}
	})

	t.Run("clear stream state restarts session", func(t *testing.T) {
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"cleanup-test","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"once"},"finish_reason":null}]}`))
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"cleanup-test","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
		// Caller is responsible for clearing state; a fresh chunk with the same
		// ID after ClearStreamState starts a new session.
		ClearStreamState("cleanup-test")
		out, _ := TranslateOpenAIToClaudeStream([]byte(`{"id":"cleanup-test","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"fresh"},"finish_reason":null}]}`))
		if !strings.Contains(string(out), "event: message_start") {
			t.Errorf("expected message_start again (fresh session), got: %s", out)
		}
	})

	t.Run("EnsureStreamClosed closes unclosed stream gracefully", func(t *testing.T) {
		const key = "ensure-closed-test"
		defer ClearStreamState(key)
		_, _ = TranslateOpenAIToClaudeStreamSession(key, []byte(`{"id":"`+key+`","model":"gemini-3.7-flash","choices":[{"index":0,"delta":{"content":"interrupted stream"},"finish_reason":null}]}`))
		closed := EnsureStreamClosed(key)
		if !strings.Contains(string(closed), "event: message_delta") || !strings.Contains(string(closed), "event: message_stop") {
			t.Errorf("expected message_delta and message_stop from EnsureStreamClosed, got: %s", closed)
		}
	})
}

// --- TranslateOpenAIToClaude (non-stream) ---

func TestTranslateOpenAIToClaude(t *testing.T) {
	t.Run("basic text response", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-123","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"Hello!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
		out, _, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, `"type":"message"`) {
			t.Errorf("expected type message, got: %s", s)
		}
		if !strings.Contains(s, `"type":"text"`) {
			t.Errorf("expected text content block, got: %s", s)
		}
		if !strings.Contains(s, `"text":"Hello!"`) {
			t.Errorf("expected Hello!, got: %s", s)
		}
		if !strings.Contains(s, `"stop_reason":"end_turn"`) {
			t.Errorf("expected end_turn, got: %s", s)
		}
		if !strings.Contains(s, `"input_tokens":10`) {
			t.Errorf("expected input_tokens 10, got: %s", s)
		}
	})

	t.Run("response with reasoning", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-r","model":"o3-mini","choices":[{"index":0,"message":{"role":"assistant","content":"Answer","reasoning_content":"Let me think..."},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":20}}`)
		out, _, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, `"type":"thinking"`) {
			t.Errorf("expected thinking block, got: %s", s)
		}
		if !strings.Contains(s, `"thinking":"Let me think..."`) {
			t.Errorf("expected reasoning text, got: %s", s)
		}
	})

	t.Run("response with tool calls", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-t","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"Read","arguments":"{\"path\":\"/tmp\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
		out, _, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, `"type":"tool_use"`) {
			t.Errorf("expected tool_use block, got: %s", s)
		}
		if !strings.Contains(s, `"name":"Read"`) {
			t.Errorf("expected tool name Read, got: %s", s)
		}
		if !strings.Contains(s, `"stop_reason":"tool_use"`) {
			t.Errorf("expected tool_use stop, got: %s", s)
		}
	})

	t.Run("empty response returns error", func(t *testing.T) {
		_, _, err := TranslateOpenAIToClaude([]byte(""))
		if err == nil {
			t.Error("expected error for empty input")
		}
	})

	t.Run("no choices returns error", func(t *testing.T) {
		_, _, err := TranslateOpenAIToClaude([]byte(`{"id":"chatcmpl-empty","model":"gpt-4o","choices":[]}`))
		if err == nil {
			t.Error("expected error for zero choices")
		}
	})

	t.Run("claude message body passes through", func(t *testing.T) {
		input := []byte(`{"id":"msg_01","type":"message","role":"assistant","model":"minimax-m3.1-flash","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":5}}`)
		out, u, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(out) != string(input) {
			t.Errorf("claude body must be relayed unchanged, got: %s", out)
		}
		if u == nil || u.PromptTokens != 12 || u.CompletionTokens != 5 {
			t.Errorf("expected claude usage extracted, got: %+v", u)
		}
	})

	t.Run("claude error envelope still fails translation", func(t *testing.T) {
		_, _, err := TranslateOpenAIToClaude([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"bad request"}}`))
		if err == nil {
			t.Error("expected error for a claude error envelope")
		}
	})

	t.Run("proxy_ prefix stripped", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-proxy","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_p","type":"function","function":{"name":"proxy_Bash","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		out, _, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(string(out), `"name":"proxy_Bash"`) {
			t.Errorf("proxy_ prefix should be stripped, got: %s", out)
		}
		if !strings.Contains(string(out), `"name":"Bash"`) {
			t.Errorf("expected Bash, got: %s", out)
		}
	})

	t.Run("usage returned to caller", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-usage","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":8}}`)
		_, u, _ := TranslateOpenAIToClaude(input)
		if u == nil {
			t.Fatal("expected usage returned")
		}
		if u.PromptTokens != 42 || u.CompletionTokens != 8 {
			t.Errorf("usage mismatch: %#v", u)
		}
	})
}

// --- Provider alias edge: knownProviders used by TranslateOpenAIToClaudeStream ---

func TestTranslateOpenAIToClaudeStream_Defaults(t *testing.T) {
	resetStreamStateForTests(t)
	// When chunk has empty ID and model
	out, err := TranslateOpenAIToClaudeStream([]byte(`{"id":"","model":"","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), `"model":"claude-3-5-sonnet"`) {
		t.Errorf("expected default model, got: %s", out)
	}
}

// --- TranslateOpenAIToClaude with reasoning_tokens in usage details ---

func TestTranslateOpenAIToClaude_CompletionTokensDetails(t *testing.T) {
	t.Run("captures reasoning_tokens from non-stream response", func(t *testing.T) {
		input := []byte(`{"id":"chatcmpl-detail","model":"o3-mini","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":99,"completion_tokens_details":{"reasoning_tokens":80}}}`)
		_, u, err := TranslateOpenAIToClaude(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if u == nil {
			t.Fatal("expected non-nil usage")
		}
		if u.PromptTokens != 10 {
			t.Errorf("expected prompt_tokens 10, got %d", u.PromptTokens)
		}
		if u.CompletionTokens != 99 {
			t.Errorf("expected completion_tokens 99, got %d", u.CompletionTokens)
		}
		if u.ReasoningTokens() != 80 {
			t.Errorf("expected reasoning_tokens 80, got %d", u.ReasoningTokens())
		}
	})
}

func TestTranslateOpenAIToClaudeStream_CompletionTokensDetails(t *testing.T) {
	resetStreamStateForTests(t)
	t.Run("captures reasoning_tokens in stream usage", func(t *testing.T) {
		id := "stream-detail"
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"` + id + `","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`))
		_, _ = TranslateOpenAIToClaudeStream([]byte(`{"id":"` + id + `","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":50,"completion_tokens_details":{"reasoning_tokens":40}}}`))
		u := GetStreamUsage(id)
		if u == nil {
			t.Fatal("expected non-nil usage")
		}
		if u.PromptTokens != 5 || u.CompletionTokens != 50 {
			t.Errorf("token mismatch: %#v", u)
		}
		if u.ReasoningTokens() != 40 {
			t.Errorf("expected reasoning_tokens 40, got %d", u.ReasoningTokens())
		}
	})
}

// toolArgChunk builds one streamed tool-call chunk carrying an argument delta.
func toolArgChunk(t *testing.T, id string, index int, args string) []byte {
	t.Helper()
	chunk, err := json.Marshal(map[string]any{
		"id": "chatcmpl-toolargs",
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index":    index,
					"id":       id,
					"function": map[string]any{"name": "write_file", "arguments": args},
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("marshal chunk: %v", err)
	}
	return chunk
}

// TestTranslateOpenAIToClaudeStream_ToolArgsAccumulateLinearly pins that one
// argument delta costs one amortized append, not a copy of the whole buffer.
// Concatenating strings reallocated and copied the buffer per delta: 4096
// deltas of 64 bytes allocated ~512 MB for a 256 KB result.
func TestTranslateOpenAIToClaudeStream_ToolArgsAccumulateLinearly(t *testing.T) {
	const sessionKey = "linear-tool-args"
	ClearStreamState(sessionKey)
	defer ClearStreamState(sessionKey)

	const deltas = 4096
	const delta = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	chunk := toolArgChunk(t, "call_1", 0, delta)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < deltas; i++ {
		if _, err := TranslateOpenAIToClaudeStreamSession(sessionKey, chunk); err != nil {
			t.Fatalf("delta %d: %v", i, err)
		}
	}
	runtime.ReadMemStats(&after)

	// Amortized growth allocates a small multiple of the final buffer; the
	// quadratic append allocated ~deltas^2/2*len(delta) bytes.
	if allocated, budget := after.TotalAlloc-before.TotalAlloc, uint64(64<<20); allocated > budget {
		t.Fatalf("%d tool-argument deltas allocated %d bytes for %d bytes of arguments, over the %d-byte budget",
			deltas, allocated, deltas*len(delta), budget)
	}
}

// TestTranslateOpenAIToClaudeStream_CapsToolArguments pins that a hostile or
// endless upstream cannot grow the argument buffers past the per-call and
// per-stream caps; before this, ToolArgBuffers had no bound at all.
func TestTranslateOpenAIToClaudeStream_CapsToolArguments(t *testing.T) {
	const chunkSize = 512 << 10
	args := strings.Repeat("a", chunkSize)

	t.Run("per tool call", func(t *testing.T) {
		const sessionKey = "cap-tool-args"
		ClearStreamState(sessionKey)
		defer ClearStreamState(sessionKey)

		sawErr := false
		for sent := 0; sent <= maxToolArgBuffer; sent += chunkSize {
			if _, err := TranslateOpenAIToClaudeStreamSession(sessionKey, toolArgChunk(t, "call_1", 0, args)); err != nil {
				sawErr = true
			}
		}

		statesMu.Lock()
		buffered := len(states[sessionKey].ToolArgBuffers[0])
		statesMu.Unlock()
		if buffered > maxToolArgBuffer {
			t.Fatalf("buffered %d argument bytes for one tool, over the %d cap", buffered, maxToolArgBuffer)
		}
		if !sawErr {
			t.Fatal("no error when the tool-argument buffer exceeded its cap")
		}
	})

	t.Run("per stream", func(t *testing.T) {
		const sessionKey = "cap-stream-args"
		ClearStreamState(sessionKey)
		defer ClearStreamState(sessionKey)

		// Each tool stays under the per-call cap; together they must not.
		const perTool = 7 << 20
		sawErr := false
		for idx := 0; idx < maxToolArgBytes/perTool+1; idx++ {
			id := fmt.Sprintf("call_%d", idx)
			for sent := 0; sent < perTool; sent += chunkSize {
				if _, err := TranslateOpenAIToClaudeStreamSession(sessionKey, toolArgChunk(t, id, idx, args)); err != nil {
					sawErr = true
				}
			}
		}

		statesMu.Lock()
		state := states[sessionKey]
		total := 0
		for _, buf := range state.ToolArgBuffers {
			total += len(buf)
		}
		statesMu.Unlock()
		if total > maxToolArgBytes {
			t.Fatalf("buffered %d argument bytes across the stream, over the %d cap", total, maxToolArgBytes)
		}
		if !sawErr {
			t.Fatal("no error when the stream's tool arguments exceeded their cap")
		}
	})
}

func TestResolveTokensCountsPrefersLedgerColumns(t *testing.T) {
	raw := []byte(`{"prompt_tokens":100,"completion_tokens":60,"reasoning_tokens":40}`)
	prompt, completion := ResolveTokensCounts(raw, 100, 100)
	if prompt != 100 || completion != 100 {
		t.Fatalf("ResolveTokensCounts() = (%d, %d), want ledger (100, 100)", prompt, completion)
	}
	prompt, completion = ResolveTokensCounts(raw, 0, 0)
	if prompt != 100 || completion != 60 {
		t.Fatalf("ResolveTokensCounts() fallback = (%d, %d), want JSON (100, 60)", prompt, completion)
	}
}

func TestParseResponseUsageKeepsXAIExclusiveCompletion(t *testing.T) {
	body := []byte(`{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":32,"completion_tokens":9,"total_tokens":135,"completion_tokens_details":{"reasoning_tokens":94}}}`)
	usage := ParseResponseUsage(body)
	if usage == nil {
		t.Fatal("expected usage")
	}
	if usage.CompletionTokens != 9 || usage.ReasoningTokens() != 94 {
		t.Fatalf("usage = prompt %d completion %d reasoning %d, want completion 9 and reasoning 94 preserved", usage.PromptTokens, usage.CompletionTokens, usage.ReasoningTokens())
	}
}
