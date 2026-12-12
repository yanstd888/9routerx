// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import (
	"strings"
	"testing"
)

// A tool that takes no input streams no input_json_delta. Its arguments must be
// closed as "{}" at content_block_stop: OpenAI clients parse the accumulated
// arguments as JSON and reject "".
func TestTranslateClaudeChunkToOpenAI_ClosesEmptyToolInput(t *testing.T) {
	state := &ClaudeToOpenAIStreamState{}
	start := []byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_time"}}`)
	if _, err := TranslateClaudeChunkToOpenAI(start, state); err != nil {
		t.Fatalf("content_block_start: %v", err)
	}
	stop := []byte(`{"type":"content_block_stop","index":0}`)
	out, err := TranslateClaudeChunkToOpenAI(stop, state)
	if err != nil {
		t.Fatalf("content_block_stop: %v", err)
	}
	if !strings.Contains(string(out), `"arguments":"{}"`) {
		t.Fatalf("content_block_stop must close a tool that streamed no input with {}, got: %s", out)
	}
	again, err := TranslateClaudeChunkToOpenAI(stop, state)
	if err != nil {
		t.Fatalf("repeated content_block_stop: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("repeated content_block_stop emitted %s, want nothing", again)
	}
}

// A tool that did stream input keeps its own arguments: the close must not
// append a second "{}" object.
func TestTranslateClaudeChunkToOpenAI_KeepsStreamedToolInput(t *testing.T) {
	state := &ClaudeToOpenAIStreamState{}
	for _, payload := range [][]byte{
		[]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_2","name":"run"}}`),
		[]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"cmd\":\"ls\"}"}}`),
	} {
		if _, err := TranslateClaudeChunkToOpenAI(payload, state); err != nil {
			t.Fatalf("payload %s: %v", payload, err)
		}
	}
	out, err := TranslateClaudeChunkToOpenAI([]byte(`{"type":"content_block_stop","index":0}`), state)
	if err != nil {
		t.Fatalf("content_block_stop: %v", err)
	}
	if strings.Contains(string(out), `"arguments":"{}"`) {
		t.Errorf("streamed input was overwritten by the empty close: %s", out)
	}
}
