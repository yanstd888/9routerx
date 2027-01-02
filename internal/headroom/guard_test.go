// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package headroom

import "testing"

// TestUnsafeForCompression_FunctionRoleError pins that a legacy role:"function"
// message carrying an error result is treated as a failed tool result under
// standard intensity, not just under extreme.
func TestUnsafeForCompression_FunctionRoleError(t *testing.T) {
	req := map[string]any{"messages": []any{
		map[string]any{"role": "function", "name": "bash", "is_error": true, "content": "exit status 1"},
	}}
	if !unsafeForCompression(req, "standard") {
		t.Fatal("unsafeForCompression(standard) = false for function-role error result, want true")
	}
}

// TestUnsafeForCompression_Extreme pins the extreme-intensity tool guard: any
// real tool result skips compression, while a null or empty tool field is not
// a tool result and a legacy role:"function" message is.
func TestUnsafeForCompression_Extreme(t *testing.T) {
	cases := []struct {
		name string
		req  map[string]any
		want bool
	}{
		{
			name: "legacy function role is a tool result",
			req: map[string]any{"messages": []any{
				map[string]any{"role": "function", "name": "bash", "content": "output"},
			}},
			want: true,
		},
		{
			name: "null tool_calls is absent",
			req: map[string]any{"messages": []any{
				map[string]any{"role": "user", "content": "hi", "tool_calls": nil},
			}},
			want: false,
		},
		{
			name: "empty tool_calls is absent",
			req: map[string]any{"messages": []any{
				map[string]any{"role": "user", "content": "hi", "tool_calls": []any{}},
			}},
			want: false,
		},
		{
			name: "non-empty function_call is present",
			req: map[string]any{"messages": []any{
				map[string]any{"role": "assistant", "function_call": map[string]any{"name": "bash"}},
			}},
			want: true,
		},
	}
	for _, c := range cases {
		if got := unsafeForCompression(c.req, "extreme"); got != c.want {
			t.Errorf("%s: unsafeForCompression(extreme) = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestHasUnsafeToolResult_FunctionRole pins that legacy role:"function"
// messages are checked against the protected/unknown tool rules like
// role:"tool" messages, including when their content is a plain string.
func TestHasUnsafeToolResult_FunctionRole(t *testing.T) {
	cases := []struct {
		name string
		msg  map[string]any
		want bool
	}{
		{"protected tool", map[string]any{"role": "function", "name": "Read", "content": "file body"}, true},
		{"unknown tool", map[string]any{"role": "function", "name": "search", "content": "results"}, true},
		{"known tool", map[string]any{"role": "function", "name": "bash", "content": "ok"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := map[string]any{"messages": []any{tc.msg}}
			if got := hasUnsafeToolResult(req); got != tc.want {
				t.Fatalf("hasUnsafeToolResult() = %v, want %v", got, tc.want)
			}
		})
	}
}
