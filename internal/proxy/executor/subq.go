// 9RouterX — SubQ Savant executor quirks.
package executor

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// ForwardSubQ normalizes the two wire quirks SubQ Savant documents before
// delegating to the shared OpenAI forwarder:
//
//   - Temperature is fixed at 1; any other value on Chat Completions is a
//     400 unsupported_value. A client temperature other than 1 is dropped
//     (the upstream default is the fixed value), so a generic client that
//     always sends temperature still works instead of hard-failing.
//   - Reasoning is always on and reasoning_effort only accepts
//     low/high/max. The generic OpenAI levels a client may send are mapped
//     onto that set (none/minimal -> low, medium -> high, xhigh -> max);
//     an unrecognized value is dropped so the upstream default (high)
//     applies rather than a 400.
func ForwardSubQ(w http.ResponseWriter, req *Request) error {
	if body, changed := normalizeSubqBody(req.Body); changed {
		req.Body = body
	}
	return ForwardOpenAI(w, req)
}

// normalizeSubqBody rewrites temperature and reasoning_effort in a Chat
// Completions body. It reports whether anything changed; a body that does
// not decode as a JSON object is returned untouched for the shared
// forwarder (and upstream) to judge.
func normalizeSubqBody(body []byte) ([]byte, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return body, false
	}
	changed := false
	if raw, ok := obj["temperature"]; ok {
		var temp float64
		if err := json.Unmarshal(raw, &temp); err != nil || temp != 1 {
			delete(obj, "temperature")
			changed = true
		}
	}
	if raw, ok := obj["reasoning_effort"]; ok {
		var effort string
		if err := json.Unmarshal(raw, &effort); err != nil {
			delete(obj, "reasoning_effort")
			changed = true
		} else if mapped, keep := subqEffort(effort); !keep {
			delete(obj, "reasoning_effort")
			changed = true
		} else if mapped != effort {
			encoded, err := json.Marshal(mapped)
			if err != nil {
				return body, false
			}
			obj["reasoning_effort"] = encoded
			changed = true
		}
	}
	if !changed {
		return body, false
	}
	// Re-marshal through the numbered decoder so large integers elsewhere
	// in the body (tool args, ids) survive the rewrite unrounded.
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var full map[string]any
	if err := dec.Decode(&full); err != nil || full == nil {
		return body, false
	}
	if _, ok := obj["temperature"]; !ok {
		delete(full, "temperature")
	}
	if raw, ok := obj["reasoning_effort"]; ok {
		var effort string
		if err := json.Unmarshal(raw, &effort); err == nil {
			full["reasoning_effort"] = effort
		}
	} else {
		delete(full, "reasoning_effort")
	}
	out, err := json.Marshal(full)
	if err != nil {
		return body, false
	}
	return out, true
}

// subqEffort maps a generic reasoning_effort onto SubQ's low/high/max set.
// keep=false means the value is unrecognized and should be dropped.
func subqEffort(effort string) (mapped string, keep bool) {
	switch effort {
	case "low", "high", "max":
		return effort, true
	case "none", "minimal":
		return "low", true
	case "medium":
		return "high", true
	case "xhigh", "ultra":
		return "max", true
	default:
		return "", false
	}
}
