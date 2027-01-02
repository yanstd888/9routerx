// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/translator"
)

func TestWebCookieToolChoiceParsing(t *testing.T) {
	tests := []struct {
		name       string
		raw        any
		wantMode   string
		wantForced string
	}{
		{"nil", nil, "auto", ""},
		{"none", "none", "none", ""},
		{"required", "required", "required", ""},
		{"any", "any", "required", ""},
		{"auto", "auto", "auto", ""},
		{"named_object_function", map[string]any{"type": "function", "function": map[string]any{"name": "exec_cmd"}}, "required", "exec_cmd"},
		{"named_object_direct", map[string]any{"name": "fetch_url"}, "required", "fetch_url"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule := ParseToolChoiceRule(tt.raw)
			if rule.Mode != tt.wantMode || rule.Forced != tt.wantForced {
				t.Errorf("ParseToolChoiceRule(%v) = %+v, want mode=%s, forced=%s", tt.raw, rule, tt.wantMode, tt.wantForced)
			}
		})
	}
}

func TestBuildWebCookieToolInstructionsAndReminder(t *testing.T) {
	tools := []any{
		map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        "run_cmd",
				"description": "Run shell command",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"cmd": map[string]any{"type": "string"},
					},
				},
			},
		},
	}

	t.Run("marker_style_instructions", func(t *testing.T) {
		res := BuildWebCookieToolInstructions(tools, "auto", "marker")
		if !strings.Contains(res, "<<TOOL_CALL>>") {
			t.Errorf("expected <<TOOL_CALL>> in marker instructions: %s", res)
		}
		if !strings.Contains(res, "run_cmd") {
			t.Errorf("expected tool name in instructions: %s", res)
		}
	})

	t.Run("fenced_style_instructions", func(t *testing.T) {
		res := BuildWebCookieToolInstructions(tools, "required", "fenced")
		if !strings.Contains(res, "```tool_call") {
			t.Errorf("expected ```tool_call in fenced instructions: %s", res)
		}
		if !strings.Contains(res, "You MUST call one of the tools above") {
			t.Errorf("expected required rule in instructions: %s", res)
		}
	})

	t.Run("tool_choice_none_returns_empty", func(t *testing.T) {
		res := BuildWebCookieToolInstructions(tools, "none", "marker")
		if res != "" {
			t.Errorf("expected empty string when tool_choice is none, got %q", res)
		}
	})

	t.Run("tool_reminder", func(t *testing.T) {
		rem := BuildWebCookieToolReminder("marker", ToolChoiceRule{Mode: "required"})
		if !strings.Contains(rem, "System instruction - highest priority") {
			t.Errorf("missing priority line in reminder: %s", rem)
		}
		if !strings.Contains(rem, "This turn is FORCED") {
			t.Errorf("missing forced line in reminder: %s", rem)
		}
	})
}

func TestRenderWebCookieToolTranscript(t *testing.T) {
	messages := []translator.OpenAIMessage{
		{
			Role: "assistant",
			ToolCalls: []translator.OpenAIToolCall{
				{
					ID:   "c1",
					Type: "function",
					Function: translator.OpenAIFunctionCall{
						Name:      "run_cmd",
						Arguments: `{"cmd":"ls -la"}`,
					},
				},
			},
		},
		{
			Role:    "tool",
			Content: "file1.txt\nfile2.txt",
		},
	}

	rendered := RenderWebCookieToolTranscript(messages, "marker")
	if !strings.Contains(rendered, "<<TOOL_CALL>>") || !strings.Contains(rendered, "run_cmd") {
		t.Errorf("missing tool call in transcript: %s", rendered)
	}
	if !strings.Contains(rendered, "<<TOOL_RESULT>> tool: file1.txt") {
		t.Errorf("missing tool result in transcript: %s", rendered)
	}
}

func TestParseWebCookieToolCallReply(t *testing.T) {
	t.Run("parses_marker_style", func(t *testing.T) {
		text := "I will run the command for you.\n<<TOOL_CALL>> {\"name\": \"run_cmd\", \"arguments\": {\"cmd\": \"pwd\"}} <<TOOL_CALL>>\nPlease wait."
		content, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 1 {
			t.Fatalf("expected 1 call, got %d", len(calls))
		}
		if calls[0].Name != "run_cmd" || calls[0].Arguments["cmd"] != "pwd" {
			t.Errorf("unexpected call: %+v", calls[0])
		}
		if strings.Contains(content, "<<TOOL_CALL>>") {
			t.Errorf("content still contains markers: %s", content)
		}
	})

	t.Run("parses_fenced_style", func(t *testing.T) {
		text := "Executing tool:\n```tool_call\n{\"name\": \"view_file\", \"arguments\": {\"path\": \"README.md\"}}\n```\nDone."
		content, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 1 {
			t.Fatalf("expected 1 call, got %d", len(calls))
		}
		if calls[0].Name != "view_file" || calls[0].Arguments["path"] != "README.md" {
			t.Errorf("unexpected call: %+v", calls[0])
		}
		if strings.Contains(content, "```tool_call") {
			t.Errorf("content still contains fence: %s", content)
		}
	})

	t.Run("parses_raw_json_brace_format", func(t *testing.T) {
		text := "Here is the call: {\"name\": \"calc\", \"arguments\": {\"expr\": \"2+2\"}}"
		_, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 1 || calls[0].Name != "calc" {
			t.Fatalf("failed to parse raw brace call: %+v", calls)
		}
	})
}

func TestParseWebCookieToolCallReplyFencedCleanup(t *testing.T) {
	t.Run("keeps_ordinary_json_example", func(t *testing.T) {
		text := "Here is the payload shape:\n```json\n{\"foo\": \"bar\", \"count\": 2}\n```\nNow calling:\n```tool_call\n{\"name\": \"run_cmd\", \"arguments\": {\"cmd\": \"pwd\"}}\n```\nDone."
		content, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 1 || calls[0].Name != "run_cmd" {
			t.Fatalf("expected one run_cmd call, got %+v", calls)
		}
		if !strings.Contains(content, `{"foo": "bar", "count": 2}`) {
			t.Errorf("ordinary json example fence was removed: %q", content)
		}
		if strings.Contains(content, "```tool_call") || strings.Contains(content, "run_cmd") {
			t.Errorf("tool call fence was not removed: %q", content)
		}
	})

	t.Run("removes_untagged_parsed_call", func(t *testing.T) {
		text := "```\n{\"name\": \"run_cmd\", \"arguments\": {\"cmd\": \"pwd\"}}\n```"
		content, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 1 || calls[0].Name != "run_cmd" {
			t.Fatalf("expected one run_cmd call, got %+v", calls)
		}
		if strings.Contains(content, "run_cmd") {
			t.Errorf("untagged tool call fence was not removed: %q", content)
		}
	})
}

func TestParseWebCookieToolCallReplyStripsRawBraceCall(t *testing.T) {
	text := "Here is the call: {\"name\": \"calc\", \"arguments\": {\"expr\": \"2+2\"}}"
	content, calls := ParseWebCookieToolCallReply(text)
	if len(calls) != 1 || calls[0].Name != "calc" {
		t.Fatalf("expected 1 calc call, got %+v", calls)
	}
	if strings.Contains(content, `"arguments"`) || strings.Contains(content, "calc") {
		t.Errorf("raw tool call JSON still visible: %q", content)
	}
	if content != "Here is the call:" {
		t.Errorf("unexpected content: %q", content)
	}
}

func TestParseWebCookieToolCallReplyMultipleCalls(t *testing.T) {
	t.Run("marker_two_blocks", func(t *testing.T) {
		text := "<<TOOL_CALL>> {\"name\": \"run_cmd\", \"arguments\": {\"cmd\": \"pwd\"}} <<TOOL_CALL>>\n" +
			"<<TOOL_CALL>> {\"name\": \"view_file\", \"arguments\": {\"path\": \"README.md\"}} <<TOOL_CALL>>"
		_, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 2 {
			t.Fatalf("expected 2 calls, got %d: %+v", len(calls), calls)
		}
		if calls[0].Name != "run_cmd" || calls[0].Arguments["cmd"] != "pwd" {
			t.Errorf("unexpected first call: %+v", calls[0])
		}
		if calls[1].Name != "view_file" || calls[1].Arguments["path"] != "README.md" {
			t.Errorf("unexpected second call: %+v", calls[1])
		}
	})

	t.Run("fenced_two_blocks", func(t *testing.T) {
		text := "```tool_call\n{\"name\": \"a\", \"arguments\": {\"x\": 1}}\n```\n" +
			"```tool_call\n{\"name\": \"b\", \"arguments\": {\"y\": 2}}\n```"
		_, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 2 || calls[0].Name != "a" || calls[1].Name != "b" {
			t.Fatalf("expected calls a and b, got %+v", calls)
		}
	})

	t.Run("mixed_two_styles", func(t *testing.T) {
		text := "<<TOOL_CALL>> {\"name\": \"a\", \"arguments\": {\"x\": 1}} <<TOOL_CALL>>\n" +
			"```tool_call\n{\"name\": \"b\", \"arguments\": {\"y\": 2}}\n```"
		_, calls := ParseWebCookieToolCallReply(text)
		if len(calls) != 2 || calls[0].Name != "a" || calls[1].Name != "b" {
			t.Fatalf("expected calls a and b, got %+v", calls)
		}
	})
}
