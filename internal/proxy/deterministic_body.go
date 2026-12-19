// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"bytes"
	stdjson "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
)

// deterministicOpts sorts map members by name. encoding/json/v2 leaves map
// members in Go's randomized iteration order by default, so the same logical
// request can serialize to different bytes on every attempt. Prefix-based
// prompt caches upstream (DeepSeek, Anthropic, OpenAI, Kimi, ...) key on the
// exact request bytes, so a randomized order turns the shared prefix of every
// turn after the first into a full cache miss. The JavaScript 9router this
// project rewrites keeps insertion order and is deterministic by construction;
// sorting restores that property here.
var deterministicOpts = json.Deterministic(true)

// canonicalChatBody re-serializes a chat-completions request body with sorted
// map members. Only bodies that look like chat requests (carry model+messages)
// are touched; OAuth token posts, Gemini payloads and other non-chat JSON pass
// through byte-identical. Serialization failure falls back to the original
// bytes, preserving the caller's behavior.
func canonicalChatBody(body []byte) []byte {
	// Validate with json/v2 first: its defaults reject duplicate member
	// names and invalid UTF-8, which the v1 decoder below would silently
	// rewrite (last duplicate wins, bad bytes become U+FFFD). A body that
	// fails strict validation passes through untouched, as it did before
	// the UseNumber decode was introduced.
	if !jsontext.Value(body).IsValid() {
		return body
	}
	// Decode with UseNumber so integers above 2^53 (ids, tool args) survive
	// the re-serialization unrounded; json/v2 decodes interface numbers as
	// float64, which silently rewrites 9007199254740993 to ...992.
	dec := stdjson.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return body
	}
	if _, err := dec.Token(); err != io.EOF {
		return body
	}
	if _, ok := m["model"]; !ok {
		return body
	}
	if _, ok := m["messages"]; !ok {
		return body
	}
	out, err := json.Marshal(m, deterministicOpts)
	if err != nil {
		return body
	}
	return out
}
