// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
// Ported from github.com/decolua/9router open-sse (MIT), muse-web executor (1742745).
package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
)

// Muse.ai media lanes, ported from upstream
// open-sse/handlers/imageProviders/muse-web.js (`useExecutor: true`): the
// image/video adapters delegate to the browser executor because the Hatch
// agent turn and the attachment download only exist there. This side resolves
// the connection's hatch_* cookie and maps the OpenAI media body onto
// executor.GenerateMusatMedia.

// musatGenerateMedia is the executor entry point. A var so the handler tests
// can drive the lanes with a mock and no browser.
var musatGenerateMedia = executor.GenerateMusatMedia

func isMusatWebProvider(provider string) bool {
	return provider == "musat-web" || provider == "musat"
}

// handleMusatWebImage serves /v1/images/generations for muse-image.
func (h *MediaHandler) handleMusatWebImage(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	var req struct {
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
		N      int    `json:"n"`
		Size   string `json:"size"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return nil
	}
	if req.Prompt == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing required field: prompt")
		return nil
	}
	n := req.N
	if n < 1 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	cookie, client, err := h.musatCookie(r.Context())
	if err != nil {
		return err
	}
	results, err := musatGenerateMedia(r.Context(), client, cookie, req.Prompt, "image", req.Size, 0, "", n)
	if err != nil {
		return err
	}
	data := make([]map[string]any, 0, len(results))
	for _, m := range results {
		entry := map[string]any{"b64_json": m.B64}
		if m.Mime != "" {
			entry["mime_type"] = m.Mime
		}
		data = append(data, entry)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	out, _ := json.Marshal(map[string]any{"created": time.Now().Unix(), "data": data})
	_, _ = w.Write(out)
	return nil
}

// handleMusatWebVideo serves /v1/videos/generations for muse-video. One turn
// only: a video turn is minutes long, so the lane never loops.
func (h *MediaHandler) handleMusatWebVideo(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	var req struct {
		Prompt  string  `json:"prompt"`
		Model   string  `json:"model"`
		Size    string  `json:"size"`
		Seconds float64 `json:"seconds"`
		Image   string  `json:"image"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return nil
	}
	if req.Prompt == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing required field: prompt")
		return nil
	}
	cookie, client, err := h.musatCookie(r.Context())
	if err != nil {
		return err
	}
	results, err := musatGenerateMedia(r.Context(), client, cookie, req.Prompt, "video", req.Size, req.Seconds, req.Image, 1)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("musat-web returned no video asset")
	}
	return writeUcMediaJSON(w, results[0].B64, results[0].Mime)
}

// musatCookie resolves an active musat-web connection and returns its pasted
// hatch_* Cookie line, mirroring grokCookie.
func (h *MediaHandler) musatCookie(ctx context.Context) (string, *http.Client, error) {
	conn, connData, err := h.ChatH.GetBestConnectionWithContext(ctx, "musat-web", "", nil, "")
	if err != nil {
		return "", nil, fmt.Errorf("no active connection for musat-web: %w", err)
	}
	if connData == nil {
		return "", nil, fmt.Errorf("no active connection for musat-web")
	}
	client, err := h.ChatH.GetClientForConnection(connData)
	if err != nil {
		return "", nil, err
	}
	if h.Repo != nil && conn != nil {
		_ = h.Repo.RecordConnectionSuccess(conn)
	}
	return chat.ExtractAPIKey(connData), client, nil
}

// writeMusatMediaError maps the executor's exported media error onto the HTTP
// response (quota 429, auth 401, timeout 504, upstream 502, policy 403).
func writeMusatMediaError(w http.ResponseWriter, err error) {
	var me *executor.MusatMediaError
	if errors.As(err, &me) {
		handlerutil.WriteJSONErrorCode(w, me.Status(), me.Code(), me.Message)
		return
	}
	handlerutil.WriteJSONError(w, http.StatusBadGateway, err.Error())
}
