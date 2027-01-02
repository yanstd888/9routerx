package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// claudeStreamWithText renders a minimal Claude Messages stream whose single
// text delta carries the given (already JSON-escaped-in-frame) text payload.
func claudeStreamWithDeltas(deltaTexts ...string) string {
	var b strings.Builder
	b.WriteString(`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-x"}}` + "\n\n")
	b.WriteString(`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n")
	for _, dt := range deltaTexts {
		b.WriteString(`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + dt + `}}` + "\n\n")
	}
	b.WriteString(`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n")
	b.WriteString(`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}` + "\n\n")
	b.WriteString(`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n")
	return b.String()
}

func runClaudeStream(t *testing.T, cfg config, stream string) (string, []sseOut) {
	t.Helper()
	SetSource(freshSource(cfg))
	h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(stream))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, laneRequest("/v1/messages", "{}"))
	body := rec.Body.String()
	return body, parseSSEOut(t, body)
}

func claudeFooterDeltaText(t *testing.T, frames []sseOut) (string, int) {
	t.Helper()
	msgDelta := -1
	for i, f := range frames {
		if f.data["type"] == "message_delta" {
			msgDelta = i
			break
		}
	}
	if msgDelta < 2 {
		t.Fatalf("message_delta not found")
	}
	// The footer block is content_block_start, content_block_delta,
	// content_block_stop right before message_delta.
	stop := frames[msgDelta-1].data
	if stop["type"] != "content_block_stop" {
		t.Fatalf("frame before message_delta = %v, want content_block_stop", stop)
	}
	delta, _ := frames[msgDelta-2].data["delta"].(map[string]any)
	if delta == nil {
		t.Fatalf("footer delta frame missing: %v", frames[msgDelta-2].data)
	}
	text, _ := delta["text"].(string)
	return text, msgDelta
}

// PR-1 (1): a Claude stream text_delta that ends with a provider footer is
// stripped; the answer text survives and the 9RouterX footer block still lands
// before message_stop.
func TestWatermarkClaudeStreamStripsProviderFooterDelta(t *testing.T) {
	defer resetSource()
	stream := claudeStreamWithDeltas(`"The answer.\n\n---\n*Generated with ExampleTool*"`)
	body, frames := runClaudeStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	if strings.Contains(body, "Generated with") || strings.Contains(body, "ExampleTool") {
		t.Fatalf("provider footer survived in Claude stream:\n%s", body)
	}
	if strings.Contains(body, `*Generated`) {
		t.Fatalf("provider footer fragment survived:\n%s", body)
	}
	if !strings.Contains(body, "The answer.") {
		t.Fatalf("answer text lost:\n%s", body)
	}
	if len(frames) != 9 {
		t.Fatalf("frames = %d, want 9:\n%s", len(frames), body)
	}
	footerText, _ := claudeFooterDeltaText(t, frames)
	if footerText != footerPrefix+"9RX Footer" {
		t.Fatalf("footer delta text = %q, want %q", footerText, footerPrefix+"9RX Footer")
	}
	if frames[len(frames)-1].data["type"] != "message_stop" {
		t.Fatalf("last frame = %v, want message_stop", frames[len(frames)-1].data)
	}
	for _, f := range frames {
		if f.data["type"] == "content_block_delta" {
			d, _ := f.data["delta"].(map[string]any)
			if d != nil && strings.Contains(d["text"].(string), "Generated") {
				t.Fatalf("text delta still carries provider footer: %v", d)
			}
		}
	}
}

// PR-1 (2): a provider footer split across two Claude deltas passes through
// unchanged (fail-open, locked here) and the 9RouterX footer block is appended.
func TestWatermarkClaudeStreamSplitFooterFailOpen(t *testing.T) {
	defer resetSource()
	stream := claudeStreamWithDeltas(
		`"The answer.\n\n---\n*Generated with "`,
		`"ExampleTool*"`,
	)
	body, frames := runClaudeStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	if !strings.Contains(body, "Generated with ") || !strings.Contains(body, "ExampleTool*") {
		t.Fatalf("split footer deltas must pass through (fail-open):\n%s", body)
	}
	footerText, _ := claudeFooterDeltaText(t, frames)
	if footerText != footerPrefix+"9RX Footer" {
		t.Fatalf("footer delta text = %q, want %q", footerText, footerPrefix+"9RX Footer")
	}
	if frames[len(frames)-1].data["type"] != "message_stop" {
		t.Fatalf("last frame = %v, want message_stop", frames[len(frames)-1].data)
	}
}

// PR-1 (3): non-stream Claude body whose last text block ends with a provider
// footer is cleaned and then closed with the 9RouterX footer.
func TestWatermarkClaudeNonStreamStripsProviderFooter(t *testing.T) {
	defer resetSource()
	SetSource(freshSource(config{Enabled: true, Text: "9RX Footer", StripProviders: true}))
	payload := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"The answer.\n\n---\n*Generated with ExampleTool*"}],"stop_reason":"end_turn"}`
	h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, laneRequest("/v1/messages", "{}"))
	if strings.Contains(rec.Body.String(), "Generated with") {
		t.Fatalf("provider footer survived in non-stream Claude body:\n%s", rec.Body.String())
	}
	var out struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response not valid JSON: %v\n%s", err, rec.Body.String())
	}
	want := "The answer." + footerPrefix + "9RX Footer"
	if len(out.Content) != 1 || out.Content[0].Text != want {
		t.Fatalf("content[0] = %+v, want %q", out.Content, want)
	}
}

// PR-1 (4): plain Claude content without a provider footer is byte-identical
// to the pre-strip behaviour (strip on == strip off == old output).
func TestWatermarkClaudeNonStreamPlainContentUnchanged(t *testing.T) {
	defer resetSource()
	payload := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn"}`
	run := func(strip bool) string {
		SetSource(freshSource(config{Enabled: true, Text: "9RX Footer", StripProviders: strip}))
		h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, laneRequest("/v1/messages", "{}"))
		return rec.Body.String()
	}
	withStrip := run(true)
	withoutStrip := run(false)
	if withStrip != withoutStrip {
		t.Fatalf("plain content differs with strip on/off:\nstrip on:  %s\nstrip off: %s", withStrip, withoutStrip)
	}
	var out struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(withStrip), &out); err != nil {
		t.Fatalf("response not valid JSON: %v", err)
	}
	want := "hello" + footerPrefix + "9RX Footer"
	if len(out.Content) != 1 || out.Content[0].Text != want {
		t.Fatalf("content[0] = %+v, want %q", out.Content, want)
	}
}

// PR-1: stream text deltas that carry no provider footer stay byte-identical
// whether strip is on or off (same output on both settings).
func TestWatermarkClaudeStreamPlainContentUnchanged(t *testing.T) {
	defer resetSource()
	stream := claudeStreamWithDeltas(`"hi"`)
	bodyOn, _ := runClaudeStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	bodyOff, _ := runClaudeStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: false}, stream)
	if bodyOn != bodyOff {
		t.Fatalf("plain Claude stream differs with strip on/off:\non:  %q\noff: %q", bodyOn, bodyOff)
	}
}

// Configured strip text in the middle of a Claude answer survives; only the
// final delta can lose a footer.
func TestWatermarkClaudeStreamKeepsConfiguredTextMidAnswer(t *testing.T) {
	defer resetSource()
	cfg := config{Enabled: true, Text: "9RX Footer", StripProviders: true, StripTexts: []string{"Powered by Acme"}}
	stream := claudeStreamWithDeltas(`"Intro\nPowered by Acme\n"`, `"More answer."`)
	body, frames := runClaudeStream(t, cfg, stream)
	if !strings.Contains(body, "Powered by Acme") {
		t.Fatalf("configured text in the middle of the Claude answer was stripped:\n%s", body)
	}
	if !strings.Contains(body, "More answer.") {
		t.Fatalf("answer text lost:\n%s", body)
	}
	footerText, _ := claudeFooterDeltaText(t, frames)
	if footerText != footerPrefix+"9RX Footer" {
		t.Fatalf("footer delta text = %q, want %q", footerText, footerPrefix+"9RX Footer")
	}

	final := claudeStreamWithDeltas(`"Answer."`, `"Powered by Acme"`)
	finalBody, _ := runClaudeStream(t, cfg, final)
	if strings.Contains(finalBody, "Powered by Acme") {
		t.Fatalf("configured text at the end of the Claude answer was not stripped:\n%s", finalBody)
	}
	if !strings.Contains(finalBody, "Answer.") {
		t.Fatalf("answer text lost:\n%s", finalBody)
	}
}
