// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package headroom

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
)

// TestCompress_ByteFloorCases tests the integrating function HeadroomClient.Compress
// against the 5% byte floor:
// (a) body grows from 7055 to 7455 bytes, expect original body back and compressed false
// (b) body shrinks from 21064 to 21054 bytes (0.047%), expect original body back and compressed false
// (c) body shrinks from 21064 to 19000 bytes, expect compressed true
func TestCompress_ByteFloorCases(t *testing.T) {
	tests := []struct {
		name           string
		bodyTargetLen  int
		expectedOutLen int
		origMsgLen     int
		compMsgLen     int
		numFloats      int
		tokensSaved    int
		wantCompressed bool
	}{
		{
			name:           "case a: body grows from 7055 to 7455 bytes",
			bodyTargetLen:  7055,
			expectedOutLen: 7455,
			origMsgLen:     100,
			compMsgLen:     80,
			numFloats:      420,
			tokensSaved:    50,
			wantCompressed: false,
		},
		{
			name:           "case b: body shrinks from 21064 to 21054 bytes (0.047%)",
			bodyTargetLen:  21064,
			expectedOutLen: 21054,
			origMsgLen:     100,
			compMsgLen:     90,
			numFloats:      0,
			tokensSaved:    50,
			wantCompressed: false,
		},
		{
			name:           "case c: body shrinks from 21064 to 19000 bytes",
			bodyTargetLen:  21064,
			expectedOutLen: 19000,
			origMsgLen:     2500,
			compMsgLen:     436,
			numFloats:      0,
			tokensSaved:    500,
			wantCompressed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origMsg := strings.Repeat("m", tt.origMsgLen)
			compMsg := strings.Repeat("m", tt.compMsgLen)

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				resp := map[string]any{
					"messages": []any{
						map[string]any{"role": "user", "content": compMsg},
					},
					"tokens_saved": tt.tokensSaved,
				}
				data, _ := json.Marshal(resp)
				_, _ = w.Write(data)
			}))
			defer ts.Close()

			var numsPart string
			if tt.numFloats > 0 {
				nums := make([]string, tt.numFloats)
				for i := range nums {
					nums[i] = "1e21"
				}
				numsPart = `,"nums":[` + strings.Join(nums, ",") + `]`
			}

			buildBody := func(padLen int) []byte {
				pad := strings.Repeat("p", padLen)
				return []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"` + origMsg + `"}]` + numsPart + `,"pad":"` + pad + `"}`)
			}

			// Calibrate padding to match tt.bodyTargetLen exactly
			rawBase := buildBody(0)
			neededPad := tt.bodyTargetLen - len(rawBase)
			if neededPad < 0 {
				t.Fatalf("targetLen %d too small for base %d", tt.bodyTargetLen, len(rawBase))
			}
			body := buildBody(neededPad)
			if len(body) != tt.bodyTargetLen {
				t.Fatalf("constructed body len = %d, want %d", len(body), tt.bodyTargetLen)
			}

			// Verify candidate re-marshal length matches tt.expectedOutLen
			var reqMap map[string]any
			if err := json.Unmarshal(body, &reqMap); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			reqMap["messages"] = []any{
				map[string]any{"role": "user", "content": compMsg},
			}
			newBody, err := json.Marshal(reqMap)
			if err != nil {
				t.Fatalf("marshal newBody: %v", err)
			}
			if len(newBody) != tt.expectedOutLen {
				t.Fatalf("marshaled newBody len = %d, want %d", len(newBody), tt.expectedOutLen)
			}

			client := NewClient(ts.URL, "", nil)
			resBody, compressed, err := client.Compress(context.Background(), body, "gpt-4o", 1000, "standard")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if compressed != tt.wantCompressed {
				t.Errorf("Compress() compressed = %v (outLen=%d), want %v", compressed, len(resBody), tt.wantCompressed)
			}
			if !tt.wantCompressed && string(resBody) != string(body) {
				t.Errorf("Compress() did not return original body on rejection")
			}
		})
	}
}

// TestCompress_RejectsBarelySmallerMessages verifies that when messages and body
// both shrink by less than the 5% threshold, phantom savings is rejected and a warning is logged.
func TestCompress_RejectsBarelySmallerMessages(t *testing.T) {
	log.ClearConsoleLogs()
	origMessage := strings.Repeat("x", 1000)
	nearlySameMessage := strings.Repeat("x", 995) // only 0.5% shrink

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"messages": []any{
				map[string]any{"role": "user", "content": nearlySameMessage},
			},
			"tokens_before": 1000,
			"tokens_after":  995,
			"tokens_saved":  500, // reporting positive token savings
		}
		data, _ := json.Marshal(resp)
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	bodyMap := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": origMessage},
		},
	}
	body, _ := json.Marshal(bodyMap)

	client := NewClient(ts.URL, "", nil)
	_, compressed, err := client.Compress(context.Background(), body, "gpt-4o", 1000, "standard")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if compressed {
		t.Fatalf("expected compression to be rejected when both messages and body shrink <5%%")
	}

	var foundWarning bool
	for _, entry := range log.ConsoleEntries() {
		if strings.Contains(entry.Line, HeadroomPhantomWarningText) {
			foundWarning = true
			break
		}
	}
	if !foundWarning {
		t.Errorf("expected phantom savings warning to be logged with %q", HeadroomPhantomWarningText)
	}
}

// TestIsHeadroomPhantomSavings_Table mirrors upstream tests/unit/headroom.test.js:
func TestIsHeadroomPhantomSavings_Table(t *testing.T) {
	tests := []struct {
		name        string
		beforeMsg   int
		afterMsg    int
		wantPhantom bool
	}{
		{"healthy message compression with large tools", 1000, 500, false},
		{"barely smaller messages", 1000, 990, true},
		{"unchanged messages", 1000, 1000, true},
		{"larger messages", 1000, 1100, true},
		{"missing message sizes", 0, 0, false},
		{"empty original messages", 0, 10, false},
		{"missing compressed size", 1000, 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stats := &HeadroomStats{TokensSaved: 500}
			diag := &HeadroomDiagnostics{
				Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: tt.beforeMsg},
				After:  HeadroomSizes{BodyBytes: 99500, MessageBytes: tt.afterMsg},
			}
			got := IsHeadroomPhantomSavings(stats, diag)
			if got != tt.wantPhantom {
				t.Errorf("IsHeadroomPhantomSavings() = %v, want %v", got, tt.wantPhantom)
			}
		})
	}
}

func TestIsHeadroomPhantomSavings_NoPositiveTokensSaved(t *testing.T) {
	diag := &HeadroomDiagnostics{
		Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: 1000},
		After:  HeadroomSizes{BodyBytes: 100000, MessageBytes: 1000},
	}

	for _, stats := range []*HeadroomStats{nil, {}, {TokensSaved: 0}, {TokensSaved: -1}} {
		if got := IsHeadroomPhantomSavings(stats, diag); got {
			t.Errorf("IsHeadroomPhantomSavings(%v) = true, want false", stats)
		}
	}
}

func TestIsHeadroomPhantomSavings_MinShrinkRatioThreshold(t *testing.T) {
	diag := &HeadroomDiagnostics{
		Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: 1000},
		After:  HeadroomSizes{BodyBytes: 99900, MessageBytes: 900}, // 10% shrink
	}
	stats := &HeadroomStats{TokensSaved: 100}

	// Default 5%: 10% >= 5%, so not phantom
	if got := IsHeadroomPhantomSavings(stats, diag); got {
		t.Errorf("expected false with default 0.05 threshold, got %v", got)
	}

	// Custom 20%: 10% < 20%, so phantom
	if got := IsHeadroomPhantomSavings(stats, diag, 0.20); !got {
		t.Errorf("expected true with 0.20 threshold, got %v", got)
	}
}

func TestIsHeadroomPhantomSavings_ClaudeSystemPromptSavings(t *testing.T) {
	// Top-level system prompt compression for Claude:
	// bodyBytes shrinks by 50%, while messageBytes does not shrink.
	stats := &HeadroomStats{TokensSaved: 500}
	diag := &HeadroomDiagnostics{
		Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: 1000},
		After:  HeadroomSizes{BodyBytes: 50000, MessageBytes: 1000},
	}
	if got := IsHeadroomPhantomSavings(stats, diag); got {
		t.Errorf("expected Claude system prompt savings not to be flagged as phantom, got %v", got)
	}
}

func TestHeadroomPhantomWarning_Text(t *testing.T) {
	diag := &HeadroomDiagnostics{
		Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: 1000},
		After:  HeadroomSizes{BodyBytes: 99500, MessageBytes: 990},
	}
	warning := FormatHeadroomPhantomWarning(diag)
	if !strings.Contains(warning, "reported token delta, but messages and outbound JSON shrank <5%") {
		t.Errorf("expected updated warning text in %q", warning)
	}
	if strings.Contains(warning, "reported token delta, but outbound JSON shrank <5%;") {
		t.Errorf("warning still contains obsolete text: %q", warning)
	}
}

// TestCompress_CommitsToolHeavyMessageSaving pins A-1: a request dominated by
// unchanged tool schemas can compress its MESSAGES heavily while the whole
// body only shrinks a few percent. The old body-only guard discarded that real
// saving; the guard now commits when either dimension shrank meaningfully, and
// still refuses a body that grows.
func TestCompress_CommitsToolHeavyMessageSaving(t *testing.T) {
	// 90 KB of tool schema that the proxy leaves untouched, plus a 20 KB
	// message list the proxy halves.
	tools := strings.Repeat("t", 90_000)
	msg := strings.Repeat("m", 20_000)
	compMsg := strings.Repeat("m", 10_000)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		data, _ := json.Marshal(map[string]any{
			"messages":     []any{map[string]any{"role": "user", "content": compMsg}},
			"tokens_saved": 4000,
		})
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	body := []byte(`{"model":"gpt-4o","tools":[{"type":"function","function":{"name":"x","parameters":{"pad":"` + tools + `"}}}],"messages":[{"role":"user","content":"` + msg + `"}]}`)
	client := NewClient(ts.URL, "", nil)
	resBody, compressed, err := client.Compress(context.Background(), body, "gpt-4o", 1000, "standard")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !compressed {
		t.Fatalf("tool-heavy request with halved messages was rejected (body %d → %d): the body-only guard discarded a real saving (A-1)", len(body), len(resBody))
	}
	if len(resBody) >= len(body) {
		t.Errorf("guard committed a body that grew: %d → %d", len(body), len(resBody))
	}
}

// TestCompress_RefusesGrowingBodyEvenWhenMessagesShrink pins the other half of
// A-1: the JSON map round-trip can inflate escapes, so a body that grows must
// never be committed even if the messages shrank.
func TestCompress_RefusesGrowingBodyEvenWhenMessagesShrink(t *testing.T) {
	// Float formatting inflates on round-trip; messages shrink by 500 bytes.
	var nums []string
	for i := 0; i < 400; i++ {
		nums = append(nums, "1e21")
	}
	msg := strings.Repeat("m", 2000)
	compMsg := strings.Repeat("m", 1500)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		data, _ := json.Marshal(map[string]any{
			"messages":     []any{map[string]any{"role": "user", "content": compMsg}},
			"tokens_saved": 100,
		})
		_, _ = w.Write(data)
	}))
	defer ts.Close()
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"` + msg + `"}],"nums":[` + strings.Join(nums, ",") + `]}`)
	client := NewClient(ts.URL, "", nil)
	resBody, compressed, err := client.Compress(context.Background(), body, "gpt-4o", 1000, "standard")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if compressed && len(resBody) >= len(body) {
		t.Errorf("guard committed a growing body (%d → %d)", len(body), len(resBody))
	}
}

// TestMinShrinkRatioForIntensity covers the intensity -> shrink-ratio map,
// including the new "extreme" level that is more sensitive to phantom savings.
func TestMinShrinkRatioForIntensity(t *testing.T) {
	cases := []struct {
		intensity string
		want      float64
	}{
		{"", 0.05},
		{"standard", 0.05},
		{"minimal", 0.02},
		{"aggressive", 0.10},
		{"extreme", 0.20},
		{"EXTREME", 0.20}, // case-insensitive
		{"bogus", 0.05},   // unknown falls back to standard
	}
	for _, c := range cases {
		got := MinShrinkRatioForIntensity(c.intensity)
		if got != c.want {
			t.Errorf("MinShrinkRatioForIntensity(%q) = %v, want %v", c.intensity, got, c.want)
		}
	}
}

// TestIsHeadroomPhantomSavings_ExtremeIntensity verifies that "extreme" raises
// the shrink bar so modest savings are treated as phantom and skipped.
func TestIsHeadroomPhantomSavings_ExtremeIntensity(t *testing.T) {
	stats := &HeadroomStats{TokensSaved: 500}
	// Body shrinks 10%, messages shrink 10%.
	diag := &HeadroomDiagnostics{
		Before: HeadroomSizes{BodyBytes: 100000, MessageBytes: 10000},
		After:  HeadroomSizes{BodyBytes: 90000, MessageBytes: 9000},
	}

	// standard (5%): 10% >= 5% -> not phantom
	if got := IsHeadroomPhantomSavings(stats, diag, MinShrinkRatioForIntensity("standard")); got {
		t.Errorf("standard: expected false, got %v", got)
	}
	// aggressive (10%): 10% == 10% boundary counts as "not enough shrink" -> phantom
	if got := IsHeadroomPhantomSavings(stats, diag, MinShrinkRatioForIntensity("aggressive")); !got {
		t.Errorf("aggressive: expected true (phantom at boundary), got %v", got)
	}
	// extreme (20%): 10% < 20% -> phantom, skipped
	if got := IsHeadroomPhantomSavings(stats, diag, MinShrinkRatioForIntensity("extreme")); !got {
		t.Errorf("extreme: expected true (phantom), got %v", got)
	}
}

// TestCompress_ExtremeSkipsToolResults verifies extreme intensity refuses to
// compress any request carrying tool results — only pure text conversations
// are compressed under extreme.
func TestCompress_ExtremeSkipsToolResults(t *testing.T) {
	// Stub returns the same messages with shortened content, preserving
	// roles and tool_calls so validateMessagesPreserved accepts it.
	longContent := strings.Repeat("x", 2000)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Read the request to echo back the same roles.
		bodyBytes, _ := io.ReadAll(r.Body)
		var reqBody map[string]any
		if err := json.Unmarshal(bodyBytes, &reqBody); err == nil {
			if msgs, ok := reqBody["messages"].([]any); ok {
				outMsgs := make([]any, 0, len(msgs))
				for _, m := range msgs {
					mm, _ := m.(map[string]any)
					if mm == nil {
						continue
					}
					outMsgs = append(outMsgs, map[string]any{
						"role":       mm["role"],
						"content":    "hi",
						"tool_calls": mm["tool_calls"],
					})
				}
				data, _ := json.Marshal(map[string]any{
					"messages":     outMsgs,
					"tokens_saved": 100,
				})
				_, _ = w.Write(data)
				return
			}
		}
		data, _ := json.Marshal(map[string]any{
			"messages":     []any{map[string]any{"role": "assistant", "content": "hi"}},
			"tokens_saved": 100,
		})
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	// A tool-using request: assistant message with tool_calls. Under extreme,
	// must NOT be compressed even though the proxy would shrink it. The guard
	// runs before any network call, so the stub is never hit.
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"assistant","content":"` + longContent + `","tool_calls":[{"id":"c1","type":"function","function":{"name":"bash","arguments":"ls -la"}}]}]}`)
	client := NewClient(ts.URL, "", nil)
	resBody, compressed, err := client.Compress(context.Background(), body, "gpt-4o", 1000, "extreme")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if compressed {
		t.Errorf("extreme: expected no compression for tool-carrying request, got compressed")
	}
	if string(resBody) != string(body) {
		t.Errorf("extreme: expected original body back")
	}

	// Standard intensity on the same tool-carrying body: may compress through
	// the normal messages path (stub returns a shorter body).
	resBodyStd, compressedStd, errStd := client.Compress(context.Background(), body, "gpt-4o", 1000, "standard")
	if errStd != nil {
		t.Fatalf("unexpected error: %v", errStd)
	}
	if !compressedStd {
		t.Errorf("standard: expected compression for tool-carrying request")
	}
	if len(resBodyStd) >= len(body) {
		t.Errorf("standard: committed a body that did not shrink (%d -> %d)", len(body), len(resBodyStd))
	}

	// A text-only request under extreme: may compress (proxy shrinks).
	textBody := []byte(`{"model":"gpt-4o","messages":[{"role":"assistant","content":"` + strings.Repeat("a", 5000) + `"}]}`)
	resBody2, compressed2, err2 := client.Compress(context.Background(), textBody, "gpt-4o", 1000, "extreme")
	if err2 != nil {
		t.Fatalf("unexpected error: %v", err2)
	}
	if !compressed2 {
		t.Errorf("extreme: expected compression for text-only request")
	}
	if len(resBody2) >= len(textBody) {
		t.Errorf("extreme: committed a body that did not shrink (%d -> %d)", len(textBody), len(resBody2))
	}
}
