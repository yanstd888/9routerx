// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
//
// Meta AI WebSocket frame builders and response parser.
// Ported from OmniRoute muse-spark-web/ws-frame.ts and response-parser.ts
// (v3.8.55 @ cc595e50, MIT).
package executor

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The two captured protobuf prompt templates (base64, from Meta AI's web
// client). HOME is used when starting a fresh conversation; CHAT is used when
// continuing an existing one. Both were updated 2026-09-05 to include
// `mode_thinking` in field 1.1.12, flags {12:1, 13:1} in field 1.7, and
// field 1.26 varint 0 — without these the gateway goes silent after 4
// messages (OmniRoute issue #10727).
//
// The templates carry static app-level constants (session token, actor id,
// locale, app id) that are NOT per-user secrets; they are sent by Meta's own
// web client identically for every user. The only user-variable field is the
// timezone (patched from system locale).
const (
	metaWSHomeTemplateB64 = "CsAGCswDCiBLQURBQlJBX19IT01FX19VTklGSUVEX0lOUFVUX0JBUhIQMTUyMjc2Mzg1NTQ3MjU0MyInNWE1Yi04ZDRlLWYwNTQtOTllZi1iMmRlLWRiMDItMGQwNS01MmM3KigqJgokNWIxMzk4YmEtZDdmYi00ZjczLWI5MTYtY2JhMzE4ODBjODVmMAU6C0hVTUFOX0FHRU5UQiIKDzg2NzA1MTMxNDc2NzY5NhIPODY3MDUxMzE0NzY3Njk2UgVFQ1RPMVoRQWJyYSBXZWIgTWFpbiBLZXliGBoSCOkHEg1tb2RlX3RoaW5raW5nIgIIAWoHV2luZG93c3IKdXNlcl9pbnB1dHpvTW96aWxsYS81LjAgKFdpbmRvd3MgTlQgMTAuMDsgV2luNjQ7IHg2NCkgQXBwbGVXZWJLaXQvNTM3LjM2IChLSFRNTCwgbGlrZSBHZWNrbykgQ2hyb21lLzE1Mi4wLjAuMCBTYWZhcmkvNTM3LjM2ggELZGVza3RvcF93ZWKaAUcKQDNlNjRlN2IwYzI4MmZiNTY3NzI0ODIxNTljZjAzMTcxNjkxYWQxYjM0ODBkNjk5M2E4NDJiMDQwMjIxZTM4YzEVAACAPxIUCPSTqtzR+oYCEPSTqtzR+oYCGAIaAiABIgAqDgip9tKHhzQY5/XSh4c0MiQ3NWExMDhlZS1hZjFiLTQyZTUtOTFhMi1jYjVkZmNhOTEwOTA6BGABaAFKBxIFemgtQ05ScgokZTc4ZWFhZjUtZTY3MC00MjczLWE1NjktZjgwMTkyNDc4MTNhGiRjZjQ4N2QyNi05MDBhLTQ3ZjYtODhjMS1iMmNkMGEwNjM4NWQiJDViMTM5OGJhLWQ3ZmItNGY3My1iOTE2LWNiYTMxODgwYzg1ZnoMIgpBc2lhL1Rva3lvggEDsAEBkgEMCgZzdG9ja3MSAggBkgENCgd3ZWF0aGVyEgIIAZIBJAoebWV0YV9rbm93bGVkZ2Vfc2VhcmNoX2Nhcm91c2VsEgIIAZIBIgocbWV0YV9jYXRhbG9nX3NlYXJjaF9jYXJvdXNlbBICCAGSARMKDW1lZGlhX2dhbGxlcnkSAggBogEBA9ABABJsCmEKJDM4NzlmMDJlLWZkNDUtNGJjNS04YjgyLTlhNDkxMDFkYjRjNhI3CiQ1YjEzOThiYS1kN2ZiLTRmNzMtYjkxNi1jYmEzMTg4MGM4NWYQqvbSh4c0GJ3ApOrrpY+OaCgBEgJIaSIDCgEw"
	metaWSChatTemplateB64 = "CsAGCswDCiBLQURBQlJBX19DSEFUX19VTklGSUVEX0lOUFVUX0JBUhIQMTUyMjc2Mzg1NTQ3MjU0MyInNWE1Yi04ZDRlLWYwNTQtOTllZi1iMmRlLWRiMDItMGQwNS01MmM3KigqJgokNWIxMzk4YmEtZDdmYi00ZjczLWI5MTYtY2JhMzE4ODBjODVmMAU6C0hVTUFOX0FHRU5UQiIKDzg2NzA1MTMxNDc2NzY5NhIPODY3MDUxMzE0NzY3Njk2UgVFQ1RPMVoRQWJyYSBXZWIgTWFpbiBLZXliGBoSCOkHEg1tb2RlX3RoaW5raW5nIgIIAWoHV2luZG93c3IKdXNlcl9pbnB1dHpvTW96aWxsYS81LjAgKFdpbmRvd3MgTlQgMTAuMDsgV2luNjQ7IHg2NCkgQXBwbGVXZWJLaXQvNTM3LjM2IChLSFRNTCwgbGlrZSBHZWNrbykgQ2hyb21lLzE1Mi4wLjAuMCBTYWZhcmkvNTM3LjM2ggELZGVza3RvcF93ZWKaAUcKQDNlNjRlN2IwYzI4MmZiNTY3NzI0ODIxNTljZjAzMTcxNjkxYWQxYjM0ODBkNjk5M2E4NDJiMDQwMjIxZTM4YzEVAACAPxIUCPSTqtzR+oYCEPSTqtzR+oYCGAIaAiABIgAqDgip9tKHhzQY5/XSh4c0MiQ3NWExMDhlZS1hZjFiLTQyZTUtOTFhMi1jYjVkZmNhOTEwOTA6BGABaAFKBxIFemgtQ05ScgokZTc4ZWFhZjUtZTY3MC00MjczLWE1NjktZjgwMTkyNDc4MTNhGiRjZjQ4N2QyNi05MDBhLTQ3ZjYtODhjMS1iMmNkMGEwNjM4NWQiJDViMTM5OGJhLWQ3ZmItNGY3My1iOTE2LWNiYTMxODgwYzg1ZnoMIgpBc2lhL1Rva3lvggEDsAEBkgEMCgZzdG9ja3MSAggBkgENCgd3ZWF0aGVyEgIIAZIBJAoebWV0YV9rbm93bGVkZ2Vfc2VhcmNoX2Nhcm91c2VsEgIIAZIBIgocbWV0YV9jYXRhbG9nX3NlYXJjaF9jYXJvdXNlbBICCAGSARMKDW1lZGlhX2dhbGxlcnkSAggBogEBA9ABABJsCmEKJDM4NzlmMDJlLWZkNDUtNGJjNS04YjgyLTlhNDkxMDFkYjRjNhI3CiQ1YjEzOThiYS1kN2ZiLTRmNzMtYjkxNi1jYmEzMTg4MGM4NWYQqvbSh4c0GJ3ApOrrpY+OaCgBEgJIaSIDCgEw"
)

// metaAIModelInfo maps a model id to its Meta AI reasoning mode.
type metaAIModelInfo struct {
	mode       string
	isThinking bool
}

var metaAIModelMap = map[string]metaAIModelInfo{
	"muse-spark":               {mode: "think_fast", isThinking: false},
	"muse-spark-thinking":      {mode: "think_hard", isThinking: true},
	"muse-spark-contemplating": {mode: "think_hard", isThinking: true},
}

// metaAIModelInfoFor returns the model info for the given model id, defaulting
// to muse-spark (think_fast) for unknown ids.
func metaAIModelInfoFor(model string) metaAIModelInfo {
	if info, ok := metaAIModelMap[model]; ok {
		return info
	}
	return metaAIModelMap["muse-spark"]
}

// metaWSWriteU24LE writes a 24-bit little-endian value into buf at offset.
func metaWSWriteU24LE(value uint32, buf []byte, offset int) {
	buf[offset] = byte(value & 0xff)
	buf[offset+1] = byte((value >> 8) & 0xff)
	buf[offset+2] = byte((value >> 16) & 0xff)
}

// metaWSBuildIntroFrame builds the intro frame the WS client sends immediately
// after the connection opens. The payload is a small JSON object naming the
// conversation and declaring the inner payload type; the 6-byte header is
// [intro_frame_type, 0, 0, u24le(payload_len)].
func metaWSBuildIntroFrame(conversationID string) []byte {
	payload, _ := json.Marshal(map[string]string{
		"x-dgw-app-x-ecto-conversation-id": conversationID,
		"x-dgw-app-client-payload-type":    "PROTO_INSIDE_JSON",
	})
	header := make([]byte, 6)
	header[0] = metaWSIntroFrameType
	// header[1] = 0, header[2] = 0 already zero.
	metaWSWriteU24LE(uint32(len(payload)), header, 3)
	return append(header, payload...)
}

// metaWSBuildPromptFrame patches the base64 template at the field paths the
// reference executor uses and wraps the result in the JSON + frame-header
// envelope the gateway expects. Returns the raw frame bytes to send over the
// WebSocket.
func metaWSBuildPromptFrame(prompt, conversationID, templateB64, requestID, userMessageID string, submittedMs int64) ([]byte, error) {
	if requestID == "" {
		requestID = metaWSRandomUUID()
	}
	if userMessageID == "" {
		userMessageID = metaWSRandomUUID()
	}
	if submittedMs == 0 {
		submittedMs = time.Now().UnixMilli()
	}
	uniqueMessageID := uint64(submittedMs)*10000 + uint64(metaWSRandomUint32()%10000)

	raw, err := base64.StdEncoding.DecodeString(templateB64)
	if err != nil {
		return nil, fmt.Errorf("meta-ws: decode template: %w", err)
	}
	fields, err := protoParseFields(raw)
	if err != nil {
		return nil, fmt.Errorf("meta-ws: parse template: %w", err)
	}

	// The reference executor uses these field paths. Some set a single nested
	// field; others set multiple sibling fields within one nested proto.
	// Each mutate is wrapped in protoTraverseAndMutate which re-serialises
	// every ancestor on the way back up.

	// Patch conversationId at [1,1,5,5,1] — double-wrapped nested field.
	if _, err := protoTraverseAndMutate(fields, []int{1, 1, 5, 5, 1},
		func(f *protoField) error { return protoSetBytes(f, []byte(conversationID)) }); err != nil {
		return nil, fmt.Errorf("meta-ws: patch conv_id[1,1,5,5,1]: %w", err)
	}

	// Patch userMessageId at [2,1,1].
	if _, err := protoTraverseAndMutate(fields, []int{2, 1},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f1 := protoFindField(nested, 1); f1 != nil {
				if err := protoSetBytes(f1, []byte(userMessageID)); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch user_msg_id[2,1,1]: %w", err)
	}

	// Patch convId + timestamps at [2,1,2].
	if _, err := protoTraverseAndMutate(fields, []int{2, 1},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f1 := protoFindField(nested, 1); f1 != nil {
				if err := protoSetBytes(f1, []byte(conversationID)); err != nil {
					return err
				}
			}
			if f2 := protoFindField(nested, 2); f2 != nil {
				if err := protoSetVarint(f2, uint64(submittedMs)); err != nil {
					return err
				}
			}
			if f3 := protoFindField(nested, 3); f3 != nil {
				if err := protoSetVarint(f3, uniqueMessageID); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch conv_ts[2,1,2]: %w", err)
	}

	// Patch prompt text at [2,2].
	if _, err := protoTraverseAndMutate(fields, []int{2},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f2 := protoFindField(nested, 2); f2 != nil {
				if err := protoSetBytes(f2, []byte(prompt)); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch prompt[2,2]: %w", err)
	}

	// Patch timestamps at [1,5] — f1=submittedMs+1, f3=submittedMs.
	if _, err := protoTraverseAndMutate(fields, []int{1},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f1 := protoFindField(nested, 1); f1 != nil {
				if err := protoSetVarint(f1, uint64(submittedMs)+1); err != nil {
					return err
				}
			}
			if f3 := protoFindField(nested, 3); f3 != nil {
				if err := protoSetVarint(f3, uint64(submittedMs)); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch ts[1,5]: %w", err)
	}

	// Patch requestId at [1,6].
	if _, err := protoTraverseAndMutate(fields, []int{1},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f6 := protoFindField(nested, 6); f6 != nil {
				if err := protoSetBytes(f6, []byte(requestID)); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch req_id[1,6]: %w", err)
	}

	// Patch conversationId at [1,10,4].
	if _, err := protoTraverseAndMutate(fields, []int{1, 10},
		func(f *protoField) error {
			nested, err := protoParseFields(f.value.([]byte))
			if err != nil {
				return err
			}
			if f4 := protoFindField(nested, 4); f4 != nil {
				if err := protoSetBytes(f4, []byte(conversationID)); err != nil {
					return err
				}
			}
			rebuilt, err := protoSerializeFields(nested)
			if err != nil {
				return err
			}
			f.value = rebuilt
			return nil
		}); err != nil {
		return nil, fmt.Errorf("meta-ws: patch conv_id[1,10,4]: %w", err)
	}

	// Re-serialize the top-level proto and base64-encode it.
	serialized, err := protoSerializeFields(fields)
	if err != nil {
		return nil, fmt.Errorf("meta-ws: serialize patched proto: %w", err)
	}
	updatedB64 := base64.StdEncoding.EncodeToString(serialized)

	inner, _ := json.Marshal(map[string]string{
		"req-id":  requestID,
		"payload": updatedB64,
	})

	// msgBody = [messageSeq(1B)=0, flag(1B)=0x80, ...inner].
	msgBody := make([]byte, 2+len(inner))
	msgBody[0] = 0 // messageSeq
	msgBody[1] = metaWSPromptFrameFlag
	copy(msgBody[2:], inner)

	// header = [prompt_frame_type, subSessionIdx_u16le=0, u24le(msgBody_len)].
	header := make([]byte, 6)
	header[0] = metaWSPromptFrameType
	// header[1..2] = 0 (subSessionIdx little-endian; already zero).
	metaWSWriteU24LE(uint32(len(msgBody)), header, 3)

	return append(header, msgBody...), nil
}

// metaWSRandomUUID generates a random UUID v4 string. Used for requestId and
// userMessageId in the prompt frame.
func metaWSRandomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// metaWSRandomUint32 returns a cryptographically random uint32.
func metaWSRandomUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.LittleEndian.Uint32(b[:])
}

// metaWSParseEvents extracts JSON objects embedded in a WS text frame. The
// gateway sends response events as concatenated JSON objects (not an SSE
// stream), each with `type: "full"` or `type: "patch"` at the top level.
//
// A brace-matching scanner is used rather than json.Decoder because the
// stream may contain non-JSON bytes between objects (padding, control bytes).
func metaWSParseEvents(payload string) []map[string]any {
	var events []map[string]any
	start := -1
	depth := 0
	inString := false
	escape := false

	for i := 0; i < len(payload); i++ {
		ch := payload[i]
		if start < 0 {
			if ch == '{' {
				start = i
				depth = 1
				inString = false
				escape = false
			}
			continue
		}
		if inString {
			if escape {
				escape = false
			} else if ch == '\\' {
				escape = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var evt map[string]any
				if json.Unmarshal([]byte(payload[start:i+1]), &evt) == nil {
					events = append(events, evt)
				}
				start = -1
			}
		}
	}
	return events
}

// metaWSChatResult holds the accumulated content and deltas from one WS chat.
type metaWSChatResult struct {
	content string
	deltas  []string
	error   string
}

// accumulate walks the parsed WS response events and fills r.content and
// r.deltas. The gateway sends either a "full" event with the complete current
// text (snapshot) or a "patch" event with an incremental delta.
func (r *metaWSChatResult) accumulate(events []map[string]any) {
	var accumulated strings.Builder
	for _, evt := range events {
		evtType, _ := evt["type"].(string)
		switch evtType {
		case "full":
			// response.sections[0].view_model.primitive.text = full snapshot.
			response, _ := evt["response"].(map[string]any)
			sections, _ := response["sections"].([]any)
			for _, section := range sections {
				s, _ := section.(map[string]any)
				viewModel, _ := s["view_model"].(map[string]any)
				primitive, _ := viewModel["primitive"].(map[string]any)
				text, _ := primitive["text"].(string)
				if text == "" {
					continue
				}
				// Only the first text-bearing section carries the streamed
				// answer; patch events also target sections/0 only.
				switch {
				case accumulated.Len() == 0:
					r.deltas = append(r.deltas, text)
				case strings.HasPrefix(text, accumulated.String()):
					if delta := text[accumulated.Len():]; delta != "" {
						r.deltas = append(r.deltas, delta)
					}
				default:
					// Snapshot was rewritten, not extended: the earlier deltas
					// no longer describe the text, so replace them instead of
					// appending the whole snapshot as a duplicate.
					r.deltas = []string{text}
				}
				accumulated.Reset()
				accumulated.WriteString(text)
				break
			}
		case "patch":
			// operations[].op = "delta", path = "/sections/0/view_model/primitive/text".
			ops, _ := evt["operations"].([]any)
			for _, opAny := range ops {
				op, _ := opAny.(map[string]any)
				opName, _ := op["op"].(string)
				path, _ := op["path"].(string)
				if opName == "delta" && path == "/sections/0/view_model/primitive/text" {
					value, _ := op["value"].(string)
					if value != "" {
						r.deltas = append(r.deltas, value)
						accumulated.WriteString(value)
					}
				}
			}
		}
	}
	r.content = accumulated.String()
}
