// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package semanticcache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/translator"
)

// BuildCacheKey generates a deterministic, collision-resistant cache key
// incorporating tenant/session isolation, model, prompt text, tools, and temperature.
func BuildCacheKey(sessionID string, req *translator.OpenAIRequest) string {
	return buildCacheKey("", sessionID, req)
}

// buildCacheKey is BuildCacheKey scoped to the API key that owns the entry.
//
// ownerID is the authenticated gateway key id, and sessionID is the optional
// client-chosen session header. The header alone cannot isolate tenants: it is
// supplied by the caller, so an unscoped key lets one client read (or pre-seed)
// another client's entry for an identical request.
func buildCacheKey(ownerID, sessionID string, req *translator.OpenAIRequest) string {
	if req == nil {
		return ""
	}

	h := sha256.New()

	// Tenant / session isolation, length-framed so a separator inside either
	// value cannot imitate the boundary between them.
	writeFramed(h, "owner", ownerID)
	writeFramed(h, "session", sessionID)

	// The whole request shapes the answer, so the whole request is hashed.
	// Field-by-field writes had drifted from the struct twice (tool_calls,
	// tool_call_id and reasoning_content were missing, as were top_p and stop)
	// and had no framing between values. The transport lane is not part of the
	// answer: laneKey namespaces stream entries separately.
	canonical := *req
	canonical.Stream = false
	encoded, err := fastjson.Marshal(canonical)
	if err != nil {
		return ""
	}
	writeFramed(h, "request", string(encoded))

	return hex.EncodeToString(h.Sum(nil))
}

// writeFramed writes one length-delimited field: the label, the value's length,
// then the value. Without the length a value containing the separator reads the
// same as two fields.
func writeFramed(h io.Writer, label, value string) {
	_, _ = h.Write([]byte(label))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(fmt.Sprintf("%d", len(value))))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(value))
	_, _ = h.Write([]byte("\n"))
}

// ExtractPromptText extracts a normalized text representation of the prompt.
func ExtractPromptText(req *translator.OpenAIRequest) string {
	if req == nil {
		return ""
	}
	var b strings.Builder
	for _, m := range req.Messages {
		b.WriteString(m.Role)
		b.WriteByte(':')
		switch v := m.Content.(type) {
		case string:
			b.WriteString(v)
		case []translator.OpenAIContentBlock:
			for _, block := range v {
				if block.Type == "text" {
					b.WriteString(block.Text)
				}
			}
		case []any:
			for _, el := range v {
				if bm, ok := el.(map[string]any); ok {
					if bm["type"] == "text" {
						if t, ok := bm["text"].(string); ok {
							b.WriteString(t)
						}
					}
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
