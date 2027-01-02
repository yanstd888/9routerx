// 9RouterX — watermark footer for the Claude Messages and OpenAI Responses
// lanes. The Chat Completions lane lives in watermark.go; this file holds the
// frame relay, the stream injectors and the non-streaming JSON injectors for
// the other two dialects.
package middleware

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// laneState carries the per-stream bookkeeping the frame relay needs.
type laneState struct {
	// claude: highest content_block index seen (-1 until the first block), so
	// the injected footer block takes the next free index.
	lastBlockIndex int
	// an answer text delta was seen on the wire, so the turn has text to
	// extend; tool-only turns stay untouched.
	sawText bool
	// responses: the part the footer belongs to, fixed when the
	// output_text.done event names it. Carriers after that (content_part.done,
	// output_item.done, response.completed) are patched only for this part.
	haveTarget   bool
	targetOut    int
	targetPart   int
	targetItemID string
	// responses: number added to every sequence_number after the injected
	// delta, so a native stream's numbering stays strictly increasing.
	seqShift int
}

// splitSSEFrame cuts the first complete event (terminated by a blank line) off
// buf. It returns the frame without its terminator, the terminator bytes as
// they appeared, the remainder, and whether a complete frame was found. Both
// LF and CRLF framing are accepted.
func splitSSEFrame(buf []byte) (frame, delim, rest []byte, ok bool) {
	lf := bytes.Index(buf, []byte("\n\n"))
	crlf := bytes.Index(buf, []byte("\r\n\r\n"))
	switch {
	case lf < 0 && crlf < 0:
		return nil, nil, buf, false
	case crlf >= 0 && (lf < 0 || crlf < lf):
		return buf[:crlf], buf[crlf : crlf+4], buf[crlf+4:], true
	default:
		return buf[:lf], buf[lf : lf+2], buf[lf+2:], true
	}
}

// sseFrame is the parsed view of one SSE event block.
type sseFrame struct {
	event string
	data  []byte
	// lines keeps every non-data line ("event: …", "id: …", comments) so a
	// rebuilt frame keeps the framing the producer chose.
	lines []string
}

// parseSSEFrame splits one event block into its event name, its joined data
// payload and the lines needed to rebuild it.
func parseSSEFrame(raw []byte) sseFrame {
	f := sseFrame{}
	var data [][]byte
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "event:"):
			f.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			f.lines = append(f.lines, line)
		case strings.HasPrefix(line, "data:"):
			data = append(data, []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))))
		default:
			if strings.TrimSpace(line) != "" {
				f.lines = append(f.lines, line)
			}
		}
	}
	f.data = bytes.Join(data, []byte("\n"))
	return f
}

// rebuild renders the frame with a replaced data payload.
func (f sseFrame) rebuild(data []byte) []byte {
	var b bytes.Buffer
	for _, line := range f.lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString("data: ")
	b.Write(data)
	b.WriteByte('\n')
	return b.Bytes()
}

// writeLaneStream relays an event stream frame by frame for the Claude
// Messages and Responses lanes. Complete SSE frames are forwarded at once;
// only an incomplete frame stays buffered, so chunk pacing is unchanged.
func (w *writer) writeLaneStream(p []byte) (int, error) {
	w.held = append(w.held, p...)
	for {
		frame, delim, rest, ok := splitSSEFrame(w.held)
		if !ok {
			break
		}
		w.held = append([]byte(nil), rest...)
		w.scan.note(frame)
		if w.strip {
			f := parseSSEFrame(frame)
			typ := f.event
			if typ == "" && len(f.data) > 0 {
				typ, _ = jsonStringField(f.data, "type")
			}
			raw := append(append([]byte(nil), frame...), delim...)
			if w.laneFrameIsContent(typ, f) {
				if err := w.flushLaneStripPending(false); err != nil {
					return 0, err
				}
				w.stripPending = raw
				continue
			}
			if len(w.stripPending) > 0 {
				w.stripQueued = append(w.stripQueued, raw...)
				if w.laneFrameIsEnd(typ) {
					if err := w.flushLaneStripPending(true); err != nil {
						return 0, err
					}
				}
				continue
			}
		}
		if err := w.emitLaneFrame(frame, delim, w.strip); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// laneFrameIsContent reports whether the frame carries answer text that
// might end with a provider footer.
func (w *writer) laneFrameIsContent(typ string, f sseFrame) bool {
	switch w.lane {
	case laneClaude:
		return typ == "content_block_delta" && bytes.Contains(f.data, []byte(`"text_delta"`)) &&
			bytes.Contains(f.data, []byte(`"text"`))
	case laneResponses:
		if typ != "response.output_text.delta" {
			return false
		}
		delta, _ := jsonStringField(f.data, "delta")
		return delta != ""
	}
	return false
}

// laneFrameIsEnd reports whether the frame closes the lane's answer, so any
// held content frame is known to be the final one.
func (w *writer) laneFrameIsEnd(typ string) bool {
	switch w.lane {
	case laneClaude:
		return typ == "message_delta" || typ == "message_stop"
	case laneResponses:
		return typ == "response.completed" || typ == "response.incomplete" || typ == "response.failed"
	}
	return false
}

// flushLaneStripPending writes the held content frame and every frame queued
// after it. Only the final group (stripFlag=true) is stripped.
func (w *writer) flushLaneStripPending(stripFlag bool) error {
	if len(w.stripPending) == 0 {
		return nil
	}
	group := w.stripPending
	w.stripPending = nil
	if len(w.stripQueued) > 0 {
		group = append(group, w.stripQueued...)
		w.stripQueued = nil
	}
	for {
		frame, delim, rest, ok := splitSSEFrame(group)
		if !ok {
			break
		}
		group = rest
		if err := w.emitLaneFrame(frame, delim, stripFlag); err != nil {
			return err
		}
	}
	if len(group) > 0 {
		return w.writeOut(group)
	}
	return nil
}

// emitLaneFrame dispatches one complete frame to the lane's transformer.
func (w *writer) emitLaneFrame(raw, delim []byte, strip bool) error {
	f := parseSSEFrame(raw)
	typ := f.event
	if typ == "" && len(f.data) > 0 {
		typ, _ = jsonStringField(f.data, "type")
	}
	if w.lane == laneClaude {
		return w.emitClaudeFrame(f, raw, delim, typ, strip)
	}
	return w.emitResponsesFrame(f, raw, delim, typ, strip)
}

// emitClaudeFrame relays one Anthropic SSE event, injecting the footer as a
// fresh text content block right before the turn closes (message_delta or
// message_stop). A turn that streamed no text delta (tool use only) is left
// untouched, mirroring the non-streaming rule.
func (w *writer) emitClaudeFrame(f sseFrame, raw, delim []byte, typ string, strip bool) error {
	switch typ {
	case "content_block_start", "content_block_delta":
		if idx, ok := jsonIntField(f.data, "index"); ok && idx > w.sse.lastBlockIndex {
			w.sse.lastBlockIndex = idx
		}
		if typ == "content_block_delta" && bytes.Contains(f.data, []byte(`"text_delta"`)) {
			w.sse.sawText = true
		}
	case "message_delta", "message_stop":
		if w.sse.sawText && !w.footerDone {
			w.footerDone = true
			if !w.scan.seen {
				if err := w.writeOut(claudeFooterFrames(w.sse.lastBlockIndex+1, w.footer)); err != nil {
					return err
				}
			}
		}
	}
	// Strip runs per delta: decode the frame's delta.text, remove one
	// recognised provider footer when strip is on, and re-encode only the
	// frames that changed. Frame count and ordering stay identical, so the
	// footer block index and message_stop position do not move. A provider
	// footer split across two deltas is not recognised (fail-open, same as the
	// chat stream lane).
	data := f.data
	if strip && typ == "content_block_delta" {
		if patched, ok := stripClaudeDeltaText(f.data, w.stripTexts); ok {
			data = patched
		}
	}
	return w.writeFrame(raw, delim, f.data, data, 0)
}

// stripClaudeDeltaText removes one recognised provider footer from the
// delta.text of a Claude content_block_delta frame. It reports ok=false (leave
// the frame byte-identical) when the frame is not a text_delta, carries no
// string text, or nothing matched.
func stripClaudeDeltaText(data []byte, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return nil, false
	}
	rawDelta, ok := obj["delta"]
	if !ok {
		return nil, false
	}
	if t, _ := jsonStringField(rawDelta, "type"); t != "text_delta" {
		return nil, false
	}
	delta, ok := decodeObject(rawDelta)
	if !ok {
		return nil, false
	}
	rawText, ok := delta["text"]
	if !ok {
		return nil, false
	}
	var textPtr *string
	if json.Unmarshal(rawText, &textPtr) != nil || textPtr == nil {
		return nil, false
	}
	stripped, changed := stripProviderFooter(*textPtr, extra...)
	if !changed {
		return nil, false
	}
	patched, err := marshalNoEscape(stripped)
	if err != nil {
		return nil, false
	}
	delta["text"] = patched
	newDelta, ok := encodeObject(delta)
	if !ok {
		return nil, false
	}
	obj["delta"] = newDelta
	newData, ok := encodeObject(obj)
	if !ok {
		return nil, false
	}
	return newData, true
}

// claudeFooterFrames renders the footer as a self-contained Anthropic text
// content block: start, one text_delta, stop — the same three events the API
// emits for a text block, at the next free block index.
func claudeFooterFrames(index int, footer string) []byte {
	start, _ := marshalNoEscape(map[string]any{
		"type":          "content_block_start",
		"index":         index,
		"content_block": map[string]any{"type": "text", "text": ""},
	})
	delta, _ := marshalNoEscape(map[string]any{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]any{"type": "text_delta", "text": footer},
	})
	stop, _ := marshalNoEscape(map[string]any{
		"type":  "content_block_stop",
		"index": index,
	})
	var b bytes.Buffer
	b.WriteString("event: content_block_start\ndata: ")
	b.Write(start)
	b.WriteString("\n\nevent: content_block_delta\ndata: ")
	b.Write(delta)
	b.WriteString("\n\nevent: content_block_stop\ndata: ")
	b.Write(stop)
	b.WriteString("\n\n")
	return b.Bytes()
}

// emitResponsesFrame relays one Responses SSE event. The footer joins the
// answer as an extra response.output_text.delta right before the part closes
// (response.output_text.done); every full-text carrier after that — done,
// content_part.done, output_item.done, response.completed/incomplete — is
// patched to the same final text so a client that reads deltas and a client
// that reads the finished response agree. A turn with no output text is left
// untouched.
func (w *writer) emitResponsesFrame(f sseFrame, raw, delim []byte, typ string, strip bool) error {
	shift := w.sse.seqShift

	switch typ {
	case "response.output_text.delta":
		w.sse.sawText = true
		data := f.data
		if strip {
			if patched, ok := stripResponsesDeltaText(f.data, w.stripTexts); ok {
				data = patched
			}
		}
		return w.writeFrame(raw, delim, f.data, data, shift)

	case "response.output_text.done":
		if w.footerDone {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		text, _ := jsonStringField(f.data, "text")
		if text == "" {
			// No answer text on this part: nothing to extend.
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		if w.scan.seen {
			// Upstream already streamed our footer (chained gateway or a
			// model echoing it): keep the response as-is, no second copy.
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		w.footerDone = true
		if outIdx, ok := jsonIntField(f.data, "output_index"); ok {
			w.sse.targetOut = outIdx
			w.sse.haveTarget = true
		}
		if part, ok := jsonIntField(f.data, "content_index"); ok {
			w.sse.targetPart = part
		}
		if id, ok := jsonStringField(f.data, "item_id"); ok {
			w.sse.targetItemID = id
		}

		// Inject the footer delta before the done frame. The injected event
		// takes the done frame's sequence_number when the stream carries one
		// (native OpenAI streams do; the gateway's translated streams do not),
		// and the done frame plus everything after it shifts up by one.
		delta := map[string]any{
			"type":          "response.output_text.delta",
			"item_id":       w.sse.targetItemID,
			"output_index":  w.sse.targetOut,
			"content_index": w.sse.targetPart,
			"delta":         w.footer,
			"logprobs":      []any{},
		}
		if seq, ok := jsonIntField(f.data, "sequence_number"); ok {
			delta["sequence_number"] = seq
			w.sse.seqShift = 1
			shift = 1
		}
		if deltaJSON, err := marshalNoEscape(delta); err == nil {
			frame := append(append([]byte("event: response.output_text.delta\ndata: "), deltaJSON...), '\n', '\n')
			if err := w.writeOut(frame); err != nil {
				return err
			}
		}
		patched, _ := patchResponsesDone(f.data, w.footer, strip, w.stripTexts)
		return w.writeFrame(raw, delim, f.data, patched, shift)

	case "response.content_part.done":
		if !w.footerDone || !w.sse.haveTarget {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		if outIdx, ok := jsonIntField(f.data, "output_index"); !ok || outIdx != w.sse.targetOut {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		if part, ok := jsonIntField(f.data, "content_index"); !ok || part != w.sse.targetPart {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		patched, _ := patchResponsesContentPart(f.data, w.footer, strip, w.stripTexts)
		return w.writeFrame(raw, delim, f.data, patched, shift)

	case "response.output_item.done":
		if !w.footerDone || !w.sse.haveTarget {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		if outIdx, ok := jsonIntField(f.data, "output_index"); !ok || outIdx != w.sse.targetOut {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		patched, _ := patchResponsesOutputItem(f.data, w.footer, w.sse.targetPart, strip, w.stripTexts)
		return w.writeFrame(raw, delim, f.data, patched, shift)

	case "response.completed", "response.incomplete":
		if !w.footerDone || !w.sse.haveTarget {
			return w.writeFrame(raw, delim, f.data, nil, shift)
		}
		patched, _ := patchResponsesCompleted(f.data, w.footer, w.sse.targetOut, w.sse.targetPart, strip, w.stripTexts)
		return w.writeFrame(raw, delim, f.data, patched, shift)

	default:
		return w.writeFrame(raw, delim, f.data, nil, shift)
	}
}

// writeFrame emits one SSE frame, replacing its JSON data when newData is set
// and applying the pending sequence shift. Untouched frames keep their original
// bytes, preserving upstream formatting.
func (w *writer) writeFrame(raw, delim, origData, newData []byte, shift int) error {
	data := newData
	if data == nil {
		data = origData
	}
	if shift != 0 {
		if shifted, ok := shiftSequence(data, shift); ok {
			data = shifted
		}
	}
	out := raw
	if !bytes.Equal(data, origData) {
		out = parseSSEFrame(raw).rebuild(data)
	}
	if err := w.writeOut(out); err != nil {
		return err
	}
	return w.writeOut(delim)
}

// shiftSequence adds delta to a frame's sequence_number when the payload has
// one. Payloads without the field are returned unchanged.
func shiftSequence(data []byte, delta int) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return data, false
	}
	raw, ok := obj["sequence_number"]
	if !ok {
		return data, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return data, false
	}
	obj["sequence_number"] = json.RawMessage(strconv.Itoa(n + delta))
	out, ok := encodeObject(obj)
	if !ok {
		return data, false
	}
	return out, true
}

// injectClaudeFooter appends footer to the last text content block of an
// Anthropic Messages body. A body with no text block (tool_use only) is
// returned unchanged — there is no answer text to extend.
//
// When strip is set, a recognised upstream provider footer at the end of the
// block's text is removed first (stripProviderFooter: allowlist, suffix-only)
// so the answer ends with the 9RouterX footer only. A block whose text already
// ends with the 9RouterX footer gets no second footer; text without a
// recognised provider footer is byte-identical to the unstripped output.
func injectClaudeFooter(body []byte, footer string, strip bool, extra ...[]string) []byte {
	top, ok := decodeObject(body)
	if !ok {
		return body
	}
	rawContent, ok := top["content"]
	if !ok {
		return body
	}
	var blocks []map[string]json.RawMessage
	if json.Unmarshal(rawContent, &blocks) != nil {
		return body
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if t := rawString(blocks[i]["type"]); t != "text" {
			continue
		}
		rawText, ok := blocks[i]["text"]
		if !ok {
			return body
		}
		var textPtr *string
		if json.Unmarshal(rawText, &textPtr) != nil || textPtr == nil {
			return body
		}
		original := *textPtr
		text := original
		strippedProviderFooter := false
		if strip {
			if stripped, changed := stripProviderFooter(text, extra...); changed {
				text = stripped
				strippedProviderFooter = true
			}
		}
		text = collapseOwnFooter(text, footer)
		if !strings.HasSuffix(strings.TrimRight(text, " 	\r\n"), strings.TrimSpace(footer)) {
			text += footer
		} else if !strippedProviderFooter && text == original {
			// Already closed with exactly one footer: without a strip change
			// the body stays byte-identical (old behaviour).
			return body
		}
		if text == original {
			return body
		}
		patched, err := marshalNoEscape(text)
		if err != nil {
			return body
		}
		blocks[i]["text"] = patched
		patchedBlocks, err := marshalNoEscape(blocks)
		if err != nil {
			return body
		}
		top["content"] = patchedBlocks
		out, ok := encodeObject(top)
		if !ok {
			return body
		}
		return out
	}
	return body
}

// injectResponsesFooter appends footer to the last output_text part of the
// last message item in a Responses object's output array. A body with no
// output text (tool calls, reasoning only) is returned unchanged.
//
// When strip is set, a recognised upstream provider footer at the end of the
// output_text part is removed first (stripProviderFooter: allowlist,
// suffix-only) before the 9RouterX footer is appended, so the response ends
// with the 9RouterX footer only. Text without a recognised provider footer is
// byte-identical to the unstripped output.
func injectResponsesFooter(body []byte, footer string, strip bool, extra ...[]string) []byte {
	top, ok := decodeObject(body)
	if !ok {
		return body
	}
	rawOut, ok := top["output"]
	if !ok {
		return body
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(rawOut, &items) != nil {
		return body
	}
	for i := len(items) - 1; i >= 0; i-- {
		if t := rawString(items[i]["type"]); t != "message" {
			continue
		}
		if !appendOutputTextPart(items[i], footer, -1, strip, extra...) {
			return body
		}
		patched, err := marshalNoEscape(items)
		if err != nil {
			return body
		}
		top["output"] = patched
		out, ok := encodeObject(top)
		if !ok {
			return body
		}
		return out
	}
	return body
}

// patchResponsesDone appends footer to a response.output_text.done frame's
// text field.
func patchResponsesDone(data []byte, footer string, strip bool, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return data, false
	}
	if !appendStringField(obj, "text", footer, strip, extra...) {
		return data, false
	}
	out, ok := encodeObject(obj)
	if !ok {
		return data, false
	}
	return out, true
}

// patchResponsesContentPart appends footer to a response.content_part.done
// frame's part.text when the part is an output_text part.
func patchResponsesContentPart(data []byte, footer string, strip bool, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return data, false
	}
	rawPart, ok := obj["part"]
	if !ok {
		return data, false
	}
	part, ok := decodeObject(rawPart)
	if !ok {
		return data, false
	}
	if t := rawString(part["type"]); t != "output_text" {
		return data, false
	}
	if !appendStringField(part, "text", footer, strip, extra...) {
		return data, false
	}
	newPart, ok := encodeObject(part)
	if !ok {
		return data, false
	}
	obj["part"] = newPart
	out, ok := encodeObject(obj)
	if !ok {
		return data, false
	}
	return out, true
}

// patchResponsesOutputItem appends footer to the output_text part of a
// response.output_item.done frame's message item.
func patchResponsesOutputItem(data []byte, footer string, part int, strip bool, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return data, false
	}
	rawItem, ok := obj["item"]
	if !ok {
		return data, false
	}
	item, ok := decodeObject(rawItem)
	if !ok {
		return data, false
	}
	if t := rawString(item["type"]); t != "message" {
		return data, false
	}
	if !appendOutputTextPart(item, footer, part, strip, extra...) {
		return data, false
	}
	newItem, ok := encodeObject(item)
	if !ok {
		return data, false
	}
	obj["item"] = newItem
	out, ok := encodeObject(obj)
	if !ok {
		return data, false
	}
	return out, true
}

// patchResponsesCompleted appends footer to the output_text part of the
// terminal response object carried by response.completed / response.incomplete.
func patchResponsesCompleted(data []byte, footer string, outIdx, part int, strip bool, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return data, false
	}
	rawResp, ok := obj["response"]
	if !ok {
		return data, false
	}
	resp, ok := decodeObject(rawResp)
	if !ok {
		return data, false
	}
	rawOut, ok := resp["output"]
	if !ok {
		return data, false
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(rawOut, &items) != nil {
		return data, false
	}
	if outIdx < 0 || outIdx >= len(items) || items[outIdx] == nil {
		return data, false
	}
	if t := rawString(items[outIdx]["type"]); t != "message" {
		return data, false
	}
	if !appendOutputTextPart(items[outIdx], footer, part, strip, extra...) {
		return data, false
	}
	newItems, err := marshalNoEscape(items)
	if err != nil {
		return data, false
	}
	resp["output"] = newItems
	newResp, ok := encodeObject(resp)
	if !ok {
		return data, false
	}
	obj["response"] = newResp
	out, ok := encodeObject(obj)
	if !ok {
		return data, false
	}
	return out, true
}

// appendOutputTextPart appends footer to an output_text part of a message
// item's content array. part >= 0 addresses that content index; part < 0 takes
// the last output_text part. Returns false when no eligible part exists or its
// text already ends with the footer.
func appendOutputTextPart(item map[string]json.RawMessage, footer string, part int, strip bool, extra ...[]string) bool {
	raw, ok := item["content"]
	if !ok {
		return false
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return false
	}
	if part >= 0 {
		if part >= len(parts) || parts[part] == nil {
			return false
		}
		if t := rawString(parts[part]["type"]); t != "output_text" {
			return false
		}
		if !appendStringField(parts[part], "text", footer, strip, extra...) {
			return false
		}
	} else {
		done := false
		for i := len(parts) - 1; i >= 0 && !done; i-- {
			if t := rawString(parts[i]["type"]); t != "output_text" {
				continue
			}
			if !appendStringField(parts[i], "text", footer, strip, extra...) {
				return false
			}
			done = true
		}
		if !done {
			return false
		}
	}
	patched, err := marshalNoEscape(parts)
	if err != nil {
		return false
	}
	item["content"] = patched
	return true
}

// injectFooterText closes text with footer, optionally stripping one
// recognised provider footer first. It reports whether the text changed: text
// without a recognised provider footer and not already closed stays identical
// input→output with the footer appended, and a text already ending with our
// footer gets no second footer (after a strip the cleaned text is still
// reported as changed). Mirrors the chat-lane guard.
func injectFooterText(text, footer string, strip bool, extra ...[]string) (string, bool) {
	original := text
	strippedProviderFooter := false
	if strip {
		if stripped, changed := stripProviderFooter(text, extra...); changed {
			text = stripped
			strippedProviderFooter = true
		}
	}
	text = collapseOwnFooter(text, footer)
	if !strings.HasSuffix(strings.TrimRight(text, " 	\r\n"), strings.TrimSpace(footer)) {
		text += footer
	} else if !strippedProviderFooter && text == original {
		return original, false
	}
	if text == original {
		return original, false
	}
	return text, true
}

// stripResponsesDeltaText removes one recognised provider footer from a
// response.output_text.delta frame's delta string. ok=false leaves the frame
// byte-identical (delta not a string, or nothing matched). The frame count and
// its sequence_number are untouched — only the delta text changes. A provider
// footer split across two deltas is not recognised (fail-open, same as the
// chat and Claude lanes); the full-text carriers still strip the assembled
// text when it arrives whole.
func stripResponsesDeltaText(data []byte, extra ...[]string) ([]byte, bool) {
	obj, ok := decodeObject(data)
	if !ok {
		return nil, false
	}
	rawDelta, ok := obj["delta"]
	if !ok {
		return nil, false
	}
	var deltaPtr *string
	if json.Unmarshal(rawDelta, &deltaPtr) != nil || deltaPtr == nil {
		return nil, false
	}
	stripped, changed := stripProviderFooter(*deltaPtr, extra...)
	if !changed {
		return nil, false
	}
	patched, err := marshalNoEscape(stripped)
	if err != nil {
		return nil, false
	}
	obj["delta"] = patched
	out, ok := encodeObject(obj)
	if !ok {
		return nil, false
	}
	return out, true
}

// appendStringField appends footer to the string field key of obj (stripping a
// recognised provider footer first when strip is set). It leaves the object
// untouched when the field is missing, not a string, or already ends with the
// footer without a strip change.
func appendStringField(obj map[string]json.RawMessage, key, footer string, strip bool, extra ...[]string) bool {
	raw, ok := obj[key]
	if !ok {
		return false
	}
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return false
	}
	newText, changed := injectFooterText(*s, footer, strip, extra...)
	if !changed {
		return false
	}
	patched, err := marshalNoEscape(newText)
	if err != nil {
		return false
	}
	obj[key] = patched
	return true
}

// decodeObject unmarshals a JSON object into a raw field map.
func decodeObject(raw []byte) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// marshalNoEscape marshals v without HTML escaping so a footer containing &,
// < or > lands on the wire as typed instead of as \u0026 / \u003c / \u003e.
// It also keeps the re-marshal of raw-field maps from re-escaping the text
// that was spliced in.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// encodeObject marshals a raw field map back to JSON.
func encodeObject(obj map[string]json.RawMessage) ([]byte, bool) {
	out, err := marshalNoEscape(obj)
	if err != nil {
		return nil, false
	}
	return out, true
}

// rawString decodes a JSON raw value expected to be a string; anything else
// yields "".
func rawString(raw json.RawMessage) string {
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return ""
	}
	return *s
}

// jsonStringField reads a top-level string field out of a JSON object.
func jsonStringField(data []byte, key string) (string, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return "", false
	}
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return "", false
	}
	return *s, true
}

// jsonIntField reads a top-level integer field out of a JSON object.
func jsonIntField(data []byte, key string) (int, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return 0, false
	}
	raw, ok := obj[key]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, false
	}
	return n, true
}
