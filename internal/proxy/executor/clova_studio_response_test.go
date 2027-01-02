package executor

import (
	json "encoding/json/v2"
	"runtime"
	"strings"
	"testing"
)

// TestClovaConvertFramesGrowLinearly pins the converted output to linear
// allocation: repeated immutable concatenation of result.frames would copy the
// whole accumulated output for every frame, so TotalAlloc grows quadratically
// with the frame count.
func TestClovaConvertFramesGrowLinearly(t *testing.T) {
	const frames = 4000
	var raw strings.Builder
	for i := 0; i < frames; i++ {
		raw.WriteString("data: {\"message\":{\"content\":\"x\"}}\n\n")
	}
	input := []byte(raw.String())

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result := clovaConvert(input, "id", "model", 0)
	runtime.ReadMemStats(&after)

	if result.chunks != frames {
		t.Fatalf("converted %d chunks, want %d", result.chunks, frames)
	}
	const budget = 64 << 20
	if got := after.TotalAlloc - before.TotalAlloc; got > budget {
		t.Fatalf("clovaConvert allocated %d bytes for %d frames, want under %d (quadratic concatenation)", got, frames, budget)
	}
}

// TestClovaConvertParallelToolCalls pins per-call stream state: each tool call
// gets its own header and index, and every partialJson fragment lands on the
// call it belongs to instead of the last one.
func TestClovaConvertParallelToolCalls(t *testing.T) {
	raw := []byte(strings.Join([]string{
		`data: {"message":{"toolCalls":[{"id":"call_1","type":"function","function":{"name":"get_weather","partialJson":"{\"city\":"}}]}}`,
		`data: {"message":{"toolCalls":[{"function":{"partialJson":"\"Paris\"}"}}]}}`,
		`data: {"message":{"toolCalls":[{"id":"call_2","type":"function","function":{"name":"get_time","partialJson":"{\"zone\":"}}]}}`,
		`data: {"message":{"toolCalls":[{"function":{"partialJson":"\"UTC\"}"}}]}}`,
		`data: {"result":{"finishReason":"tool_calls"}}`,
	}, "\n\n") + "\n\n")

	result := clovaConvert(raw, "id", "model", 0)

	if len(result.toolCalls) != 2 {
		t.Fatalf("got %d tool calls, want 2: %v", len(result.toolCalls), result.toolCalls)
	}
	for i, want := range []struct{ id, name, arguments string }{
		{"call_1", "get_weather", `{"city":"Paris"}`},
		{"call_2", "get_time", `{"zone":"UTC"}`},
	} {
		call, _ := result.toolCalls[i].(map[string]any)
		fn, _ := call["function"].(map[string]any)
		if call["id"] != want.id || fn["name"] != want.name || fn["arguments"] != want.arguments {
			t.Errorf("tool call %d = %v, want id=%s name=%s arguments=%s", i, call, want.id, want.name, want.arguments)
		}
	}

	var deltas []map[string]any
	for _, block := range strings.Split(result.frames.String(), "\n\n") {
		payload, ok := strings.CutPrefix(block, "data: ")
		if !ok || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					ToolCalls []map[string]any `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("decode chunk %q: %v", payload, err)
		}
		for _, choice := range chunk.Choices {
			deltas = append(deltas, choice.Delta.ToolCalls...)
		}
	}

	want := []struct {
		index     float64
		id        string
		arguments string
	}{
		{0, "call_1", ""},
		{0, "", `{"city":`},
		{0, "", `"Paris"}`},
		{1, "call_2", ""},
		{1, "", `{"zone":`},
		{1, "", `"UTC"}`},
	}
	if len(deltas) != len(want) {
		t.Fatalf("emitted %d tool-call deltas, want %d: %v", len(deltas), len(want), deltas)
	}
	for i, w := range want {
		if deltas[i]["index"] != w.index {
			t.Errorf("delta %d index = %v, want %v", i, deltas[i]["index"], w.index)
		}
		if id, _ := deltas[i]["id"].(string); id != w.id {
			t.Errorf("delta %d id = %q, want %q", i, id, w.id)
		}
		fn, _ := deltas[i]["function"].(map[string]any)
		if args, _ := fn["arguments"].(string); args != w.arguments {
			t.Errorf("delta %d arguments = %q, want %q", i, args, w.arguments)
		}
	}
}
