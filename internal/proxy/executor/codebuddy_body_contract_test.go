// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTransformCodebuddyBody_CliBodyContract pins the D5-FA-1 fix: the intl
// CLI body contract (stream_options.include_usage, cache_retention,
// extra_vars.harnessMetadata) must be injected on every call per OmniRoute
// codebuddy-intl/body.ts applyCliBody.
func TestTransformCodebuddyBody_CliBodyContract(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`)
	result, err := transformCodebuddyBody(body)
	if err != nil {
		t.Fatalf("transformCodebuddyBody error: %v", err)
	}

	var reqMap map[string]any
	if err := json.Unmarshal(result, &reqMap); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}

	// stream_options.include_usage must be true
	so, ok := reqMap["stream_options"].(map[string]any)
	if !ok {
		t.Fatal("stream_options missing or not an object")
	}
	if so["include_usage"] != true {
		t.Errorf("stream_options.include_usage = %v, want true", so["include_usage"])
	}

	// cache_retention must be "long"
	if reqMap["cache_retention"] != "long" {
		t.Errorf("cache_retention = %v, want \"long\"", reqMap["cache_retention"])
	}

	// extra_vars.harnessMetadata must be a JSON string (not nested object)
	extraVars, ok := reqMap["extra_vars"].(map[string]any)
	if !ok {
		t.Fatal("extra_vars missing or not an object")
	}
	harnessMeta, ok := extraVars["harnessMetadata"].(string)
	if !ok {
		t.Errorf("extra_vars.harnessMetadata is %T, want string", extraVars["harnessMetadata"])
	}
	if !strings.Contains(harnessMeta, "sessionId") {
		t.Errorf("harnessMetadata missing sessionId: %q", harnessMeta)
	}
}
