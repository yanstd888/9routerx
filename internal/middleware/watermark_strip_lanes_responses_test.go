package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func responsesFrame(event string, obj map[string]any) string {
	b, _ := marshalNoEscape(obj)
	return "event: " + event + "\ndata: " + string(b) + "\n\n"
}

// responsesStreamWithText renders a minimal native Responses stream (8 frames)
// where every full-text carrier carries fullText and the single delta carries
// deltaText. withSeq adds a running sequence_number like native OpenAI streams.
func responsesStreamWithText(deltaText, fullText string, withSeq bool) string {
	var sb strings.Builder
	seq := 0
	add := func(event string, obj map[string]any) {
		if withSeq {
			obj["sequence_number"] = seq
			seq++
		}
		sb.WriteString(responsesFrame(event, obj))
	}
	add("response.created", map[string]any{
		"type":     "response.created",
		"response": map[string]any{"id": "resp_1", "object": "response", "status": "in_progress", "output": []any{}},
	})
	add("response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": 0,
		"item": map[string]any{"id": "msg_1", "type": "message", "content": []any{}, "role": "assistant"},
	})
	add("response.content_part.added", map[string]any{
		"type": "response.content_part.added", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": ""},
	})
	add("response.output_text.delta", map[string]any{
		"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"delta": deltaText, "logprobs": []any{},
	})
	add("response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"text": fullText, "logprobs": []any{},
	})
	add("response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText},
	})
	add("response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": 0,
		"item": map[string]any{"id": "msg_1", "type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText}}},
	})
	add("response.completed", map[string]any{
		"type": "response.completed",
		"response": map[string]any{"id": "resp_1", "object": "response", "status": "completed",
			"output": []any{map[string]any{"id": "msg_1", "type": "message", "role": "assistant",
				"content": []any{map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText}}}}},
	})
	return sb.String()
}

func runResponsesStream(t *testing.T, cfg config, stream string) (string, []sseOut) {
	t.Helper()
	SetSource(freshSource(cfg))
	h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(stream))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, laneRequest("/v1/responses", "{}"))
	body := rec.Body.String()
	return body, parseSSEOut(t, body)
}

func responsesCarrierTexts(t *testing.T, frames []sseOut) (doneText, partText, itemText, completedText string) {
	t.Helper()
	for _, f := range frames {
		switch f.data["type"] {
		case "response.output_text.done":
			doneText, _ = f.data["text"].(string)
		case "response.content_part.done":
			part, _ := f.data["part"].(map[string]any)
			partText, _ = part["text"].(string)
		case "response.output_item.done":
			item, _ := f.data["item"].(map[string]any)
			content, _ := item["content"].([]any)
			p0, _ := content[0].(map[string]any)
			itemText, _ = p0["text"].(string)
		case "response.completed":
			resp, _ := f.data["response"].(map[string]any)
			out, _ := resp["output"].([]any)
			item0, _ := out[0].(map[string]any)
			content, _ := item0["content"].([]any)
			p0, _ := content[0].(map[string]any)
			completedText, _ = p0["text"].(string)
		}
	}
	return
}

// PR-2 (1): a Responses stream delta whose text ends with a provider footer is
// stripped; the 9RouterX footer delta replaces it before done/completed and
// every full-text carrier is clean.
func TestWatermarkResponsesStreamStripsProviderFooterDelta(t *testing.T) {
	defer resetSource()
	providerText := "answer\n\n---\n*Generated with ExampleTool*"
	stream := responsesStreamWithText(providerText, providerText, false)
	body, frames := runResponsesStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	if strings.Contains(body, "Generated with") || strings.Contains(body, "ExampleTool") {
		t.Fatalf("provider footer survived in Responses stream:\n%s", body)
	}
	if len(frames) != 9 {
		t.Fatalf("frames = %d, want 9 (8 upstream + injected delta):\n%s", len(frames), body)
	}
	doneIdx := -1
	for i, f := range frames {
		if f.data["type"] == "response.output_text.done" {
			doneIdx = i
		}
	}
	if doneIdx < 1 {
		t.Fatalf("output_text.done not found")
	}
	inj := frames[doneIdx-1]
	if inj.data["type"] != "response.output_text.delta" || inj.data["delta"] != footerPrefix+"9RX Footer" {
		t.Fatalf("frame before done = %v, want the injected footer delta", inj.data)
	}
	if frames[doneIdx-1].event != "response.output_text.delta" {
		t.Fatalf("injected frame event = %q", frames[doneIdx-1].event)
	}
	want := "answer" + footerPrefix + "9RX Footer"
	doneText, partText, itemText, completedText := responsesCarrierTexts(t, frames)
	if doneText != want || partText != want || itemText != want || completedText != want {
		t.Fatalf("carrier texts = %q / %q / %q / %q, want all %q", doneText, partText, itemText, completedText, want)
	}
	if frames[len(frames)-1].data["type"] != "response.completed" {
		t.Fatalf("last frame = %v, want response.completed", frames[len(frames)-1].data)
	}
	// Answer text survived in the delta.
	foundAnswer := false
	for _, f := range frames {
		if f.data["type"] == "response.output_text.delta" {
			if d, _ := f.data["delta"].(string); d == "answer" {
				foundAnswer = true
			}
		}
	}
	if !foundAnswer {
		t.Fatalf("stripped delta should carry the answer text only:\n%s", body)
	}
}

// PR-2 (2): stripping a delta must not shift sequence_number — the numbering
// is identical with strip on and off.
func TestWatermarkResponsesStreamStripKeepsSequenceNumbers(t *testing.T) {
	defer resetSource()
	providerText := "answer\n\n---\n*Generated with ExampleTool*"
	stream := responsesStreamWithText(providerText, providerText, true)
	_, framesOn := runResponsesStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	_, framesOff := runResponsesStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: false}, stream)
	if len(framesOn) != len(framesOff) {
		t.Fatalf("frame count differs: on=%d off=%d", len(framesOn), len(framesOff))
	}
	prev := -1.0
	for i := range framesOn {
		on, ok1 := framesOn[i].data["sequence_number"].(float64)
		off, ok2 := framesOff[i].data["sequence_number"].(float64)
		if !ok1 || !ok2 {
			t.Fatalf("frame %d missing sequence_number: on=%v off=%v", i, framesOn[i].data, framesOff[i].data)
		}
		if on != off {
			t.Fatalf("sequence_number shifted at frame %d: on=%v off=%v", i, on, off)
		}
		if on <= prev {
			t.Fatalf("sequence not strictly increasing at frame %d: %v after %v", i, on, prev)
		}
		prev = on
	}
	// Strip really happened (provider footer gone, 9RX footer delta present).
	if strings.Contains(rawJoin(framesOn), "Generated with") {
		t.Fatalf("provider footer survived with strip on")
	}
}

func rawJoin(frames []sseOut) string {
	var b strings.Builder
	for _, f := range frames {
		b.WriteString(f.raw)
	}
	return b.String()
}

// responsesStreamWithDeltas renders a native Responses stream with one
// output_text.delta per delta and fullText on every full-text carrier.
func responsesStreamWithDeltas(deltas []string, fullText string) string {
	var sb strings.Builder
	add := func(event string, obj map[string]any) {
		sb.WriteString(responsesFrame(event, obj))
	}
	add("response.created", map[string]any{
		"type":     "response.created",
		"response": map[string]any{"id": "resp_1", "object": "response", "status": "in_progress", "output": []any{}},
	})
	add("response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": 0,
		"item": map[string]any{"id": "msg_1", "type": "message", "content": []any{}, "role": "assistant"},
	})
	add("response.content_part.added", map[string]any{
		"type": "response.content_part.added", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": ""},
	})
	for _, d := range deltas {
		add("response.output_text.delta", map[string]any{
			"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0,
			"delta": d, "logprobs": []any{},
		})
	}
	add("response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"text": fullText, "logprobs": []any{},
	})
	add("response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": "msg_1", "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText},
	})
	add("response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": 0,
		"item": map[string]any{"id": "msg_1", "type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText}}},
	})
	add("response.completed", map[string]any{
		"type": "response.completed",
		"response": map[string]any{"id": "resp_1", "object": "response", "status": "completed",
			"output": []any{map[string]any{"id": "msg_1", "type": "message", "role": "assistant",
				"content": []any{map[string]any{"type": "output_text", "annotations": []any{}, "logprobs": []any{}, "text": fullText}}}}},
	})
	return sb.String()
}

// Configured strip text in the middle of a Responses answer survives; only
// the final delta can lose a footer.
func TestWatermarkResponsesStreamKeepsConfiguredTextMidAnswer(t *testing.T) {
	defer resetSource()
	cfg := config{Enabled: true, Text: "9RX Footer", StripProviders: true, StripTexts: []string{"Powered by Acme"}}
	full := "Intro\nPowered by Acme\nMore answer."
	stream := responsesStreamWithDeltas([]string{"Intro\nPowered by Acme\n", "More answer."}, full)
	body, _ := runResponsesStream(t, cfg, stream)
	if !strings.Contains(body, "Powered by Acme") {
		t.Fatalf("configured text in the middle of the Responses answer was stripped:\n%s", body)
	}
	if !strings.Contains(body, "More answer.") {
		t.Fatalf("answer text lost:\n%s", body)
	}

	stream = responsesStreamWithDeltas([]string{"Answer.\n", "Powered by Acme"}, "Answer.\nPowered by Acme")
	body, _ = runResponsesStream(t, cfg, stream)
	if strings.Contains(body, "Powered by Acme") {
		t.Fatalf("configured text at the end of the Responses answer was not stripped:\n%s", body)
	}
	if !strings.Contains(body, "Answer.") {
		t.Fatalf("answer text lost:\n%s", body)
	}
}

// PR-2 (3): non-stream Responses body whose output_text ends with a provider
// footer is cleaned and closed with the 9RouterX footer.
func TestWatermarkResponsesNonStreamStripsProviderFooter(t *testing.T) {
	defer resetSource()
	SetSource(freshSource(config{Enabled: true, Text: "9RX Footer", StripProviders: true}))
	providerText := "answer\n\n---\n*Generated with ExampleTool*"
	payload := `{"id":"resp_1","object":"response","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","annotations":[],"text":` + mustJSON(providerText) + `}]}]}`
	h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, laneRequest("/v1/responses", "{}"))
	if strings.Contains(rec.Body.String(), "Generated with") {
		t.Fatalf("provider footer survived in non-stream Responses body:\n%s", rec.Body.String())
	}
	var out struct {
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response not valid JSON: %v\n%s", err, rec.Body.String())
	}
	want := "answer" + footerPrefix + "9RX Footer"
	if len(out.Output) != 1 || len(out.Output[0].Content) != 1 || out.Output[0].Content[0].Text != want {
		t.Fatalf("output_text = %+v, want %q", out.Output, want)
	}
}

func mustJSON(s string) string {
	b, _ := marshalNoEscape(s)
	return string(b)
}

// PR-2 (4): plain Responses content without a provider footer is byte-identical
// with strip on and off.
func TestWatermarkResponsesNonStreamPlainContentUnchanged(t *testing.T) {
	defer resetSource()
	payload := `{"id":"resp_1","object":"response","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","annotations":[],"text":"hello"}]}]}`
	run := func(strip bool) string {
		SetSource(freshSource(config{Enabled: true, Text: "9RX Footer", StripProviders: strip}))
		h := Watermark(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, laneRequest("/v1/responses", "{}"))
		return rec.Body.String()
	}
	withStrip := run(true)
	withoutStrip := run(false)
	if withStrip != withoutStrip {
		t.Fatalf("plain content differs with strip on/off:\non:  %s\noff: %s", withStrip, withoutStrip)
	}
	if !strings.Contains(withStrip, mustJSON("hello"+footerPrefix+"9RX Footer")) {
		t.Fatalf("expected footer in output: %s", withStrip)
	}
}

// PR-2: plain Responses stream is identical with strip on and off.
func TestWatermarkResponsesStreamPlainContentUnchanged(t *testing.T) {
	defer resetSource()
	stream := responsesStreamWithText("hi", "hi", true)
	bodyOn, _ := runResponsesStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: true}, stream)
	bodyOff, _ := runResponsesStream(t, config{Enabled: true, Text: "9RX Footer", StripProviders: false}, stream)
	if bodyOn != bodyOff {
		t.Fatalf("plain Responses stream differs with strip on/off:\non:  %q\noff: %q", bodyOn, bodyOff)
	}
}
