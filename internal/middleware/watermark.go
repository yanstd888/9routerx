// 9RouterX — watermark footer middleware.
// Appends an operator-configurable footer to every API-key response body on the
// three completion lanes:
//   - /v1/chat/completions: non-streaming JSON gets the footer appended to
//     choices[0].message.content; streaming responses get one extra delta chunk
//     immediately before the `data: [DONE]` sentinel.
//   - /v1/messages (Claude Messages): non-streaming JSON gets the footer
//     appended to the last text content block; streaming responses get one
//     extra text content block right before message_delta/message_stop.
//   - /v1/responses (OpenAI Responses): non-streaming JSON gets the footer
//     appended to the last output_text part; streaming responses get one extra
//     response.output_text.delta right before response.output_text.done and
//     every full-text carrier after it is patched to the same text.
//
// A turn that produced no answer text (tool calls only, reasoning only) is
// never touched: there is no answer to extend.
package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultText is the shipped footer when the operator has not set one.
	// WatermarkDefaultText is the shipped footer: a three-line community
	// footer. Kept in sync with db.DefaultSettings/GetWatermarkConfig by
	// TestWatermarkDefaultMatchesDB.
	WatermarkDefaultText = "Support & Join our community :\n9RouterX - https://yanstd888.github.io/9routerx/\nTelegram - https://t.me/aiclub_id"
	// footerPrefix separates the answer from the footer inside content.
	footerPrefix = "\n\n---\n"
	// doneSentinel is the OpenAI stream terminator this middleware anchors on.
	doneSentinel = "data: [DONE]"
	// cacheTTL bounds how long a settings read is reused on the hot path.
	cacheTTL = 5 * time.Second
)

// config is one snapshot of the watermark settings.
type config struct {
	Enabled bool
	Text    string
	// StripProviders removes a recognised upstream provider footer from the
	// end of content before the 9RouterX footer is injected.
	StripProviders bool
	// StripTexts extends the provider-footer allowlist.
	StripTexts []string
}

// Source supplies the current settings; wired to the repo at startup.
type Source func() config

// WatermarkConfig is the exported snapshot for startup wiring. The fields
// MUST match config exactly: SetWatermarkSource converts between them directly
// (`config(c)`), so a field missing here is silently dropped.
type WatermarkConfig struct {
	Enabled        bool
	Text           string
	StripProviders bool
	StripTexts     []string
}

var (
	srcMu    sync.RWMutex
	src      Source
	cached   config
	cachedAt time.Time
	// gen bumps on every Invalidate/SetSource so a settings read that raced
	// with a write cannot store its stale snapshot afterwards.
	gen uint64
)

// SetSource wires the settings provider once at startup.
func SetSource(s Source) {
	srcMu.Lock()
	defer srcMu.Unlock()
	src = s
	cachedAt = time.Time{}
	gen++
}

// Invalidate drops the cached snapshot; HandleUpdateSettings calls it after a
// successful write so a settings change lands on the next request.
func Invalidate() {
	srcMu.Lock()
	defer srcMu.Unlock()
	cachedAt = time.Time{}
	gen++
}

// current resolves the active config: cached within the TTL, re-read after it.
func current() config {
	srcMu.RLock()
	s, at, g := src, cachedAt, gen
	srcMu.RUnlock()
	if s == nil {
		return config{Enabled: true, Text: WatermarkDefaultText}
	}
	if time.Since(at) < cacheTTL {
		srcMu.RLock()
		defer srcMu.RUnlock()
		return cached
	}
	c := s()
	srcMu.Lock()
	// Store only when no invalidation landed while the source was read, so a
	// settings change is never overwritten by a pre-change snapshot.
	if gen == g {
		cached = c
		cachedAt = time.Now()
	}
	srcMu.Unlock()
	return c
}

// lane is the wire dialect of the completion endpoint being watermarked.
type lane int

const (
	laneChat lane = iota
	laneClaude
	laneResponses
)

// laneForPath maps a request path to its wire dialect. RequestLogger strips
// the virtual /v1 prefix before routing, so the engine routes arrive as
// "/chat/completions", "/messages" and "/responses"; the suffix match accepts
// the /v1 form too. Sibling routes (count_tokens, responses/compact,
// embeddings) do not end in a completion suffix and stay out of scope.
func laneForPath(path string) (lane, bool) {
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return laneChat, true
	case strings.HasSuffix(path, "/messages"):
		return laneClaude, true
	case strings.HasSuffix(path, "/responses"):
		return laneResponses, true
	}
	return laneChat, false
}

// Watermark wraps the api-key group. Disabled or blank-text installs pay one
// config read and pass through untouched.
func Watermark(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := current()
		ln, ok := laneForPath(r.URL.Path)
		if !cfg.Enabled || strings.TrimSpace(cfg.Text) == "" || !ok {
			next.ServeHTTP(w, r)
			return
		}
		footer := footerPrefix + cfg.Text
		ww := &writer{ResponseWriter: w, footer: footer, strip: cfg.StripProviders, stripTexts: stripTextsExcludingOwn(cfg.StripTexts, footer), lineStart: true, lane: ln, sse: laneState{lastBlockIndex: -1}, scan: footerScan{needle: jsonStringBody(footer)}}
		next.ServeHTTP(ww, r)
		ww.finish()
	})
}

type mode int

const (
	modeUndecided mode = iota
	modeStream
	modeBuffer
)

// writer defers the footer decision: streaming responses are relayed with the
// sentinel intercepted, everything else is buffered until the handler returns.
type writer struct {
	http.ResponseWriter
	footer string
	// strip removes one recognised upstream provider footer from the end of
	// the content before the 9RouterX footer is injected (non-stream lane in
	// this PR; the stream lane follows in the next one).
	strip      bool
	stripTexts []string
	// Streaming strip holds the latest content frame (plus any frames after it)
	// until more content arrives or the stream ends, so footer removal is only
	// ever applied to the end of the answer.
	stripPending []byte
	stripQueued  []byte
	stripPartial []byte
	lane         lane
	sse          laneState
	mode         mode
	buf          bytes.Buffer
	held         []byte
	sawContent   bool
	footerDone   bool
	headerDone   bool
	lineStart    bool
	status       int
	// scan notices when upstream already streamed our footer, so a chained
	// gateway (or a model echoing an earlier footer) never gets a second copy.
	scan footerScan
}

// footerScan matches needle across write boundaries while keeping only
// len(needle)-1 bytes of overlap.
type footerScan struct {
	needle []byte
	tail   []byte
	seen   bool
}

func (s *footerScan) note(b []byte) {
	if s.seen || len(s.needle) == 0 || len(b) == 0 {
		return
	}
	buf := b
	if len(s.tail) > 0 {
		buf = append(append([]byte(nil), s.tail...), b...)
	}
	if bytes.Contains(buf, s.needle) {
		s.seen = true
		s.tail = nil
		return
	}
	keep := len(s.needle) - 1
	if len(buf) > keep {
		buf = buf[len(buf)-keep:]
	}
	s.tail = append([]byte(nil), buf...)
}

// jsonStringBody returns s as it appears inside a JSON string literal.
func jsonStringBody(s string) []byte {
	b, err := marshalNoEscape(s)
	if err != nil || len(b) < 2 {
		return nil
	}
	return b[1 : len(b)-1]
}

// WriteHeader records the status and picks the mode from the declared content
// type: event streams intercept, everything else buffers.
func (w *writer) WriteHeader(status int) {
	w.headerDone = true
	w.status = status
	if w.mode == modeUndecided {
		if strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
			w.mode = modeStream
		} else {
			w.mode = modeBuffer
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write routes one chunk: stream bytes pass through the sentinel interceptor,
// buffer bytes accumulate for the finish-time splice.
func (w *writer) Write(p []byte) (int, error) {
	if w.mode == modeUndecided {
		// Body before a declared content type: sniff the wire shape. SSE
		// frames always start with a "data:" or "event:" line.
		if len(p) > 0 && (bytes.HasPrefix(p, []byte("data:")) || bytes.HasPrefix(p, []byte("event:"))) {
			w.mode = modeStream
		} else {
			w.mode = modeBuffer
		}
	}
	if w.mode == modeStream {
		if w.lane == laneChat {
			return w.writeStream(p)
		}
		return w.writeLaneStream(p)
	}
	w.buf.Write(p)
	return len(p), nil
}

// Flush releases every complete event held back for sentinel detection, then
// forwards to the underlying flusher so SSE chunk pacing is unchanged. Only a
// tail that could still grow into the [DONE] sentinel stays withheld. A flush
// before the first body byte also locks in stream mode: a handler that flushes
// first is announcing an event stream.
func (w *writer) Flush() {
	if w.mode == modeUndecided {
		w.mode = modeStream
	}
	if w.mode == modeStream && w.lane == laneChat {
		_ = w.emitHeld()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// writeStream relays p, withholding only a tail that could be the start of a
// sentinel split across two writes. When the sentinel arrives, the pending
// prefix is written first, then the footer chunk, then the sentinel — [DONE]
// stays the final frame on the wire.
func (w *writer) writeStream(p []byte) (int, error) {
	w.held = append(w.held, p...)
	if idx := w.findSentinel(); idx >= 0 {
		prefix := w.held[:idx]
		w.sawContent = w.sawContent || bytes.Contains(prefix, []byte(`"content"`))
		if err := w.writeUpstream(prefix); err != nil {
			return 0, err
		}
		if err := w.flushStripPending(true); err != nil {
			return 0, err
		}
		if !w.footerDone && w.sawContent {
			w.footerDone = true
			if !w.scan.seen {
				if err := w.writeOut(w.footerFrame()); err != nil {
					return 0, err
				}
			}
		}
		rest := append([]byte(nil), w.held[idx+len(doneSentinel):]...)
		w.held = nil
		if err := w.writeOut([]byte(doneSentinel)); err != nil {
			return 0, err
		}
		if err := w.writeUpstream(rest); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if err := w.emitHeld(); err != nil {
		return 0, err
	}
	return len(p), nil
}

// writeOut forwards b to the underlying writer and tracks whether the next
// byte starts a fresh line.
func (w *writer) writeOut(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	if _, err := w.ResponseWriter.Write(b); err != nil {
		return err
	}
	w.lineStart = b[len(b)-1] == '\n'
	return nil
}

// writeUpstream forwards upstream stream bytes to the client, stripping a
// recognised provider footer from the FINAL complete SSE data frame when strip
// is on (chat lane). The latest content frame is held until more content
// arrives or [DONE] is seen, so a footer-like line in the middle of the answer
// is never removed. Incomplete trailing bytes stay partial until the next write.
func (w *writer) writeUpstream(b []byte) error {
	w.scan.note(b)
	if !w.strip || w.lane != laneChat {
		return w.writeOut(b)
	}
	if len(w.stripPartial) > 0 {
		b = append(append([]byte(nil), w.stripPartial...), b...)
		w.stripPartial = nil
	}
	for {
		frame, delim, rest, ok := splitSSEFrame(b)
		if !ok {
			break
		}
		b = rest
		raw := make([]byte, 0, len(frame)+len(delim))
		raw = append(raw, frame...)
		raw = append(raw, delim...)
		content, ok := chatFrameDeltaContent(frame)
		if ok && content != "" {
			if err := w.flushStripPending(false); err != nil {
				return err
			}
			w.stripPending = raw
			w.sawContent = true
			continue
		}
		if len(w.stripPending) > 0 {
			w.stripQueued = append(w.stripQueued, raw...)
		} else if err := w.writeOut(raw); err != nil {
			return err
		}
	}
	w.stripPartial = append(w.stripPartial, b...)
	return nil
}

// flushStripPending writes the held final-content group. stripFlag is true
// only when the group is known to be the end of the answer; otherwise every
// held frame is forwarded byte-identical.
func (w *writer) flushStripPending(stripFlag bool) error {
	if len(w.stripPending) == 0 {
		return nil
	}
	pending := w.stripPending
	w.stripPending = nil
	if stripFlag {
		pending = stripProviderFooterFrames(pending, w.stripTexts)
	}
	if err := w.writeOut(pending); err != nil {
		return err
	}
	if len(w.stripQueued) > 0 {
		queued := w.stripQueued
		w.stripQueued = nil
		if err := w.writeOut(queued); err != nil {
			return err
		}
	}
	return nil
}

// chatFrameDeltaContent returns choices[0].delta.content when the frame is a
// complete chat-completions data frame carrying a string content field.
func chatFrameDeltaContent(frame []byte) (string, bool) {
	const prefix = "data: "
	if !bytes.HasPrefix(frame, []byte(prefix)) {
		return "", false
	}
	payload := frame[len(prefix):]
	if bytes.HasSuffix(payload, []byte("\r")) {
		payload = payload[:len(payload)-1]
	}
	var top struct {
		Choices []struct {
			Delta struct {
				Content *string `json:"content"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal(payload, &top) != nil || len(top.Choices) == 0 || top.Choices[0].Delta.Content == nil {
		return "", false
	}
	return *top.Choices[0].Delta.Content, true
}

// stripProviderFooterFrames rewrites complete SSE frames ("data: {...}\n\n")
// whose choices[0].delta.content ends with a recognised provider footer. A
// frame without a match (a tool-call delta, a role-only delta), a frame that
// is not JSON, and a trailing partial frame are returned byte-identical. Only
// complete frames already present in b are examined.
//
// Fail-open, documented limitation (r2 backlog): a provider footer split
// across two consecutive deltas is not recognised — each delta's content ends
// mid-footer, the suffix matcher does not match, and both deltas pass through.
// The common case (a provider gateway injecting its footer as one whole delta)
// is handled.
func stripProviderFooterFrames(b []byte, extra ...[]string) []byte {
	const sep = "\n\n"
	if !bytes.Contains(b, []byte(sep)) {
		return b
	}
	var out []byte
	changed := false
	rest := b
	for {
		i := bytes.Index(rest, []byte(sep))
		if i < 0 {
			out = append(out, rest...)
			break
		}
		frame := rest[:i]
		if replaced, ok := stripProviderFooterFrame(frame, extra...); ok {
			out = append(out, replaced...)
			changed = true
		} else {
			out = append(out, frame...)
		}
		out = append(out, sep...)
		rest = rest[i+len(sep):]
	}
	if !changed {
		return b
	}
	return out
}

// stripProviderFooterFrame rewrites one "data: {...}" SSE frame when its
// choices[0].delta.content ends with a recognised provider footer. It reports
// ok=false (leave the frame byte-identical) for anything else: non-data
// frames, non-JSON payloads, missing/non-string content, tool-call deltas.
func stripProviderFooterFrame(frame []byte, extra ...[]string) ([]byte, bool) {
	const prefix = "data: "
	if !bytes.HasPrefix(frame, []byte(prefix)) {
		return nil, false
	}
	payload := frame[len(prefix):]
	var trailing []byte
	if bytes.HasSuffix(payload, []byte("\r")) {
		payload = payload[:len(payload)-1]
		trailing = []byte("\r")
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(payload, &top) != nil {
		return nil, false
	}
	rawChoices, ok := top["choices"]
	if !ok {
		return nil, false
	}
	var choices []map[string]json.RawMessage
	if json.Unmarshal(rawChoices, &choices) != nil || len(choices) == 0 {
		return nil, false
	}
	rawDelta, ok := choices[0]["delta"]
	if !ok {
		return nil, false
	}
	var delta map[string]json.RawMessage
	if json.Unmarshal(rawDelta, &delta) != nil {
		return nil, false
	}
	rawContent, ok := delta["content"]
	if !ok {
		return nil, false
	}
	var contentPtr *string
	if json.Unmarshal(rawContent, &contentPtr) != nil || contentPtr == nil {
		return nil, false
	}
	stripped, changed := stripProviderFooter(*contentPtr, extra...)
	if !changed {
		return nil, false
	}
	var err error
	patched, err := marshalNoEscape(stripped)
	if err != nil {
		return nil, false
	}
	delta["content"] = patched
	if choices[0]["delta"], err = marshalNoEscape(delta); err != nil {
		return nil, false
	}
	if top["choices"], err = marshalNoEscape(choices); err != nil {
		return nil, false
	}
	out, err := marshalNoEscape(top)
	if err != nil {
		return nil, false
	}
	frameOut := append([]byte(prefix), out...)
	frameOut = append(frameOut, trailing...)
	return frameOut, true
}

// emitHeld writes every held byte except a tail that is still a proper prefix
// of the sentinel, so complete events are never delayed behind a flush.
func (w *writer) emitHeld() error {
	keep := w.sentinelTail()
	emit := w.held[:len(w.held)-keep]
	if len(emit) > 0 {
		w.sawContent = w.sawContent || bytes.Contains(emit, []byte(`"content"`))
		if err := w.writeUpstream(emit); err != nil {
			return err
		}
	}
	w.held = append([]byte(nil), w.held[len(w.held)-keep:]...)
	return nil
}

// sentinelTail returns the length of the longest suffix of held that is a
// proper prefix of doneSentinel.
func (w *writer) sentinelTail() int {
	max := len(doneSentinel) - 1
	if len(w.held) < max {
		max = len(w.held)
	}
	for n := max; n > 0; n-- {
		if bytes.HasSuffix(w.held, []byte(doneSentinel[:n])) {
			return n
		}
	}
	return 0
}

// findSentinel returns the index of a [DONE] sentinel that starts a line (an
// SSE data field), or -1. The literal inside a JSON string payload is not a
// sentinel.
func (w *writer) findSentinel() int {
	for off := 0; off < len(w.held); {
		i := bytes.Index(w.held[off:], []byte(doneSentinel))
		if i < 0 {
			return -1
		}
		idx := off + i
		if (idx > 0 && w.held[idx-1] == '\n') || (idx == 0 && w.lineStart) {
			return idx
		}
		off = idx + 1
	}
	return -1
}

// footerFrame builds the OpenAI delta chunk carrying the footer text.
func (w *writer) footerFrame() []byte {
	payload, err := marshalNoEscape(map[string]any{
		"id":      "chatcmpl-watermark",
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   "",
		"choices": []map[string]any{{
			"index": 0,
			"delta": map[string]any{"content": w.footer},
		}},
	})
	if err != nil {
		return nil
	}
	return append(append([]byte("data: "), payload...), '\n', '\n')
}

// finish runs after the handler returns: buffered bodies get the footer
// spliced into choices[0].message.content, then flushed to the client. A
// body that will not parse, a non-200 status, or a missing string content is
// written verbatim — a cosmetic feature must never corrupt an answer.
func (w *writer) finish() {
	if w.mode == modeStream {
		// A stream that ended without [DONE] still has to deliver the bytes
		// the handler already wrote: drain the holdback verbatim.
		if len(w.held) > 0 {
			drain := w.held
			w.held = nil
			if w.strip && w.lane == laneChat {
				_ = w.writeUpstream(drain)
			} else {
				_, _ = w.ResponseWriter.Write(drain)
			}
		}
		if w.strip && w.lane != laneChat {
			_ = w.flushLaneStripPending(true)
		}
		if w.strip && w.lane == laneChat {
			_ = w.flushStripPending(true)
			if len(w.stripPartial) > 0 {
				_ = w.writeOut(w.stripPartial)
				w.stripPartial = nil
			}
		}
		return
	}
	if w.mode != modeBuffer || w.footerDone {
		return
	}
	body := w.buf.Bytes()
	// A handler may write the body without an explicit WriteHeader (implicit
	// 200); only a declared non-200 status suppresses the footer.
	if len(body) == 0 || (w.headerDone && w.status != 0 && w.status != http.StatusOK) {
		_, _ = w.ResponseWriter.Write(body)
		return
	}
	var out []byte
	switch w.lane {
	case laneClaude:
		out = injectClaudeFooter(body, w.footer, w.strip, w.stripTexts)
	case laneResponses:
		out = injectResponsesFooter(body, w.footer, w.strip, w.stripTexts)
	default:
		out = injectJSONFooter(body, w.footer, w.strip, w.stripTexts)
	}
	_, _ = w.ResponseWriter.Write(out)
}

// collapseOwnFooter keeps at most one copy of footer at the end of content:
// repeated copies (a chained gateway or a model echoing earlier turns) are
// removed, and the caller appends exactly one when none remains.
func collapseOwnFooter(content, footer string) string {
	marker := strings.TrimSpace(footer)
	if marker == "" {
		return content
	}
	rest := strings.TrimRight(content, " \t\r\n")
	copies := 0
	for strings.HasSuffix(rest, marker) {
		copies++
		rest = strings.TrimRight(rest[:len(rest)-len(marker)], " \t\r\n")
	}
	if copies <= 1 {
		return content
	}
	return rest + footer
}

// injectJSONFooter appends footer to choices[0].message.content when that
// content is a JSON string; anything else returns body unchanged. Splicing is
// done per level with RawMessage so untouched fields keep their bytes.
//
// When strip is set, a recognised upstream provider footer at the end of the
// content is removed first (stripProviderFooter: allowlist, suffix-only), so
// the response ends with the 9RouterX footer instead of stacking two
// watermarks. Content without a recognised footer is byte-identical to the
// unstripped output.
func injectJSONFooter(body []byte, footer string, strip bool, extra ...[]string) []byte {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return body
	}
	rawChoices, ok := top["choices"]
	if !ok {
		return body
	}
	var choices []map[string]json.RawMessage
	if json.Unmarshal(rawChoices, &choices) != nil || len(choices) == 0 {
		return body
	}
	rawMsg, ok := choices[0]["message"]
	if !ok {
		return body
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(rawMsg, &msg) != nil {
		return body
	}
	rawContent, ok := msg["content"]
	if !ok {
		return body
	}
	// A JSON null (tool-call responses) must stay null: unmarshal through a
	// pointer, which leaves nil for null and errors for non-strings.
	var contentPtr *string
	if json.Unmarshal(rawContent, &contentPtr) != nil || contentPtr == nil {
		return body
	}
	original := *contentPtr
	content := original
	strippedProviderFooter := false
	if strip {
		if stripped, ok := stripProviderFooter(content, extra...); ok {
			content = stripped
			strippedProviderFooter = true
		}
	}
	content = collapseOwnFooter(content, footer)
	if !strings.HasSuffix(strings.TrimRight(content, " 	\r\n"), strings.TrimSpace(footer)) {
		content += footer
	} else if !strippedProviderFooter && content == original {
		// The content already ends with exactly one footer: keep the body
		// byte-identical (old behaviour).
		return body
	}
	if content == original {
		return body
	}
	patched, err := marshalNoEscape(content)
	if err != nil {
		return body
	}
	msg["content"] = patched
	if choices[0]["message"], err = marshalNoEscape(msg); err != nil {
		return body
	}
	if top["choices"], err = marshalNoEscape(choices); err != nil {
		return body
	}
	out, err := marshalNoEscape(top)
	if err != nil {
		return body
	}
	return out
}

// SetWatermarkSource wires the settings provider (called once at startup).
func SetWatermarkSource(s func() WatermarkConfig) {
	SetSource(func() config {
		c := s()
		return config(c)
	})
}

// InvalidateWatermark drops the cached snapshot after a settings write.
func InvalidateWatermark() { Invalidate() }
