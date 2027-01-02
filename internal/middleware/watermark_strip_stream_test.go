package middleware

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func runStream(t *testing.T, cfg config, frames ...string) string {
	t.Helper()
	SetSource(freshSource(cfg))
	h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, f := range frames {
			_, _ = w.Write([]byte(f))
		}
	}))
	rec := recordStatus(h)(jsonReq(t, "{}"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	return rec.Body.String()
}

const doneFrame = "data: [DONE]\n\n"

func contentFrame(jsonContent string) string {
	return `data: {"choices":[{"delta":{"content":` + jsonContent + `}}]}` + "\n\n"
}

// PR-4 (1): a provider footer arriving as one whole delta is stripped, the
// answer text survives, and the 9RouterX footer lands before [DONE].
func TestWatermarkStreamStripsProviderFooterDelta(t *testing.T) {
	defer resetSource()
	body := runStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true},
		contentFrame(`"The answer.\n\n---\n*Generated with ExampleTool*"`),
		doneFrame,
	)
	if strings.Contains(body, "Generated with") || strings.Contains(body, "ExampleTool") {
		t.Fatalf("provider footer survived in the stream:\n%s", body)
	}
	idxAnswer := strings.Index(body, "The answer.")
	idxFooter := strings.Index(body, wireFooter(footerPrefix+"9RX Footer"))
	idxDone := strings.Index(body, "data: [DONE]")
	if idxAnswer < 0 || idxFooter < 0 || idxDone < 0 {
		t.Fatalf("missing pieces: answer=%d footer=%d done=%d\n%s", idxAnswer, idxFooter, idxDone, body)
	}
	if idxAnswer > idxFooter || idxFooter > idxDone {
		t.Fatalf("order wrong (answer %d, footer %d, done %d):\n%s", idxAnswer, idxFooter, idxDone, body)
	}
	if !strings.HasSuffix(strings.TrimSpace(body), "data: [DONE]") {
		t.Fatalf("[DONE] not final:\n%s", body)
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") || line == "data: [DONE]" {
			continue
		}
		if payload := strings.TrimSpace(strings.TrimPrefix(line, "data:")); payload != "" && !json.Valid([]byte(payload)) {
			t.Fatalf("frame is not valid JSON: %q", line)
		}
	}
}

// PR-4 (2): a provider footer split across two deltas is NOT recognised — both
// deltas pass through as-is and the 9RouterX footer is appended after them
// (fail-open, locked by this test; backlog for r2).
func TestWatermarkStreamSplitFooterFailOpen(t *testing.T) {
	defer resetSource()
	body := runStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true},
		contentFrame(`"The answer.\n\n---\n*Generated with "`),
		contentFrame(`"ExampleTool*"`),
		doneFrame,
	)
	if !strings.Contains(body, "Generated with ") || !strings.Contains(body, "ExampleTool*") {
		t.Fatalf("split footer deltas must pass through (fail-open):\n%s", body)
	}
	idxFooter := strings.Index(body, wireFooter(footerPrefix+"9RX Footer"))
	idxDone := strings.Index(body, "data: [DONE]")
	if idxFooter < 0 || idxDone < 0 || idxFooter > idxDone {
		t.Fatalf("9RX footer missing or after [DONE]:\n%s", body)
	}
}

// PR-4 (3): when stripping empties the content the event is still sent, with
// content:"" — not dropped, not merged.
func TestWatermarkStreamStrippedContentEmptyEventKept(t *testing.T) {
	defer resetSource()
	body := runStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true},
		contentFrame(`"*Generated with ExampleTool*"`),
		doneFrame,
	)
	if strings.Contains(body, "Generated with") {
		t.Fatalf("provider footer survived:\n%s", body)
	}
	if !strings.Contains(body, `"delta":{"content":""}`) {
		t.Fatalf("emptied delta event was dropped instead of sent with content:\"\":\n%s", body)
	}
	idxEmpty := strings.Index(body, `"delta":{"content":""}`)
	idxFooter := strings.Index(body, wireFooter(footerPrefix+"9RX Footer"))
	idxDone := strings.Index(body, "data: [DONE]")
	if idxEmpty > idxFooter || idxFooter > idxDone {
		t.Fatalf("event order wrong (empty %d, footer %d, done %d):\n%s", idxEmpty, idxFooter, idxDone, body)
	}
}

// PR-4 (4): a tool-call delta (no delta.content) is forwarded byte-identical.
func TestWatermarkStreamToolCallDeltaUntouched(t *testing.T) {
	defer resetSource()
	toolFrame := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":"ls -la"}}]}}]}` + "\n\n"
	body := runStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true},
		toolFrame,
		contentFrame(`"done"`),
		doneFrame,
	)
	if !strings.Contains(body, toolFrame) {
		t.Fatalf("tool-call frame was altered:\n%s", body)
	}
}

// Strip off: the provider footer stays and the 9RouterX footer is appended
// after it (unchanged pre-PR-4 behaviour).
func TestWatermarkStreamKeepsProviderFooterWhenStripDisabled(t *testing.T) {
	defer resetSource()
	body := runStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: false},
		contentFrame(`"The answer.\n\n---\n*Generated with ExampleTool*"`),
		doneFrame,
	)
	if !strings.Contains(body, "Generated with ExampleTool*") {
		t.Fatalf("provider footer stripped while the toggle is off:\n%s", body)
	}
	idxFooter := strings.Index(body, wireFooter(footerPrefix+"9RX Footer"))
	idxDone := strings.Index(body, "data: [DONE]")
	if idxFooter < 0 || idxDone < 0 || idxFooter > idxDone {
		t.Fatalf("9RX footer missing or after [DONE]:\n%s", body)
	}
}

// A configured strip text inside the answer is preserved: only the text that
// ends the answer can be a footer. The same text as the final delta is still
// stripped.
func TestWatermarkStreamKeepsConfiguredTextMidAnswer(t *testing.T) {
	defer resetSource()
	cfg := config{Enabled: true, Text: "9RX Footer", StripProviders: true, StripTexts: []string{"Powered by Acme"}}
	body := runStream(t, cfg,
		contentFrame(`"Intro\nPowered by Acme\n"`),
		contentFrame(`"More answer."`),
		doneFrame,
	)
	if !strings.Contains(body, "Powered by Acme") {
		t.Fatalf("configured text in the middle of the answer was stripped:\n%s", body)
	}
	if !strings.Contains(body, "More answer.") {
		t.Fatalf("answer text lost:\n%s", body)
	}
	idxFooter := strings.Index(body, wireFooter(footerPrefix+"9RX Footer"))
	idxDone := strings.Index(body, "data: [DONE]")
	if idxFooter < 0 || idxDone < 0 || idxFooter > idxDone {
		t.Fatalf("9RX footer missing or after [DONE]:\n%s", body)
	}

	final := runStream(t, cfg,
		contentFrame(`"Answer."`),
		contentFrame(`"Powered by Acme"`),
		doneFrame,
	)
	if strings.Contains(final, "Powered by Acme") {
		t.Fatalf("configured text at the end of the answer was not stripped:\n%s", final)
	}
	if !strings.Contains(final, "Answer.") {
		t.Fatalf("answer text lost:\n%s", final)
	}
}
