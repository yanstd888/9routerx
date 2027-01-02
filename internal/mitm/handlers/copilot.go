// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	json "encoding/json/v2"
	"net/http"
	"strings"
)

// HandleCopilot intercepts GitHub Copilot requests and forwards to 9router chat completions.
func HandleCopilot(w http.ResponseWriter, r *http.Request, body []byte) {
	var reqBody map[string]any
	if err := json.Unmarshal(body, &reqBody); err != nil {
		SendError(w, http.StatusBadRequest, "invalid Copilot request body")
		return
	}

	model, _ := reqBody["model"].(string)
	if model != "" && !strings.Contains(model, "/") {
		reqBody["model"] = "github/" + model
	}
	forwardBody, err := json.Marshal(reqBody)
	if err != nil {
		SendError(w, http.StatusInternalServerError, "failed to marshal Copilot request")
		return
	}

	upstream, err := FetchRouter(r.Context(), forwardBody, "/v1/chat/completions", r.Header, "")
	if err != nil {
		SendError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer func() { _ = upstream.Body.Close() }()

	if upstream.Header.Get("Content-Type") == "text/event-stream" {
		_ = PipeSSE(upstream, w)
	} else {
		if err := PipeJSON(upstream, w); err != nil {
			SendError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
}
