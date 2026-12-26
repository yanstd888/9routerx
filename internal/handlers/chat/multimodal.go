// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"errors"
	"fmt"
	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/middleware"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/yanstd888/9routerx/internal/constants"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
)

// multimodalPath returns the sub-endpoint URL for a multimodal service.
// It checks provider-specific sub-endpoint URLs first, then falls back to
// swapping /chat/completions suffix in the base URL.
func multimodalPath(cfg *providers.ProviderConfig, path string) string {
	switch {
	case path == "/images/generations" && cfg.ImageURL != "":
		return cfg.ImageURL
	case path == "/audio/speech" && cfg.TTSURL != "":
		return cfg.TTSURL
	case path == "/audio/transcriptions" && cfg.STTURL != "":
		return cfg.STTURL
	case strings.HasPrefix(path, "/videos") && cfg.VideoURL != "":
		return cfg.VideoURL
	}
	if strings.Contains(cfg.BaseURL, "/chat/completions") {
		return strings.Replace(cfg.BaseURL, "/chat/completions", path, 1)
	}
	return strings.TrimRight(cfg.BaseURL, "/") + path
}

// modelsProviderCtx holds the resolved connection + config for a single-model forward.
type modelsProviderCtx struct {
	conn        *models.ProviderConnection
	connData    *ConnectionData
	providerCfg *providers.ProviderConfig
	apiKey      string
	modelInfo   *ModelInfo
}

// resolveSingleModel resolves the model and looks up the best connection/config.
func (h *ChatHandler) resolveSingleModel(body []byte) (*ModelInfo, *modelsProviderCtx, error) {
	var reqBody struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reqBody); err != nil {
		return nil, nil, fmt.Errorf("invalid JSON body")
	}
	if reqBody.Model == "" {
		return nil, nil, fmt.Errorf("missing model")
	}

	modelInfo, err := h.resolveModel(reqBody.Model)
	if err != nil {
		return nil, nil, err
	}

	return h.buildProviderCtx(modelInfo)
}

// buildProviderCtx looks up the connection and config for an already-resolved model.
func (h *ChatHandler) buildProviderCtx(modelInfo *ModelInfo) (*ModelInfo, *modelsProviderCtx, error) {
	conn, connData, err := h.getBestConnection(modelInfo.Provider, modelInfo.ConnectionID, nil, modelInfo.Model)
	if err != nil {
		return nil, nil, err
	}
	providerCfg, err := h.getProviderConfig(modelInfo.Provider, connData)
	if err != nil {
		return nil, nil, err
	}
	apiKey := extractAPIKey(connData)
	if apiKey == "" {
		return nil, nil, fmt.Errorf("no API key found")
	}
	ctx := &modelsProviderCtx{
		conn:        conn,
		connData:    connData,
		providerCfg: providerCfg,
		apiKey:      apiKey,
		modelInfo:   modelInfo,
	}
	return modelInfo, ctx, nil
}

// statusForModelErr maps a resolve/connection error to an HTTP status.
func statusForModelErr(err error) int {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no active connections"), strings.Contains(msg, "not found"):
		return http.StatusNotFound
	case strings.Contains(msg, "no API key"):
		return http.StatusUnauthorized
	default:
		return http.StatusBadRequest
	}
}

// upstreamErrorDetail drops the request URL from *url.Error: the console
// buffer is readable by every dashboard session, and the URL can carry query
// credentials. The operation and the transport cause keep the diagnostic value.
func upstreamErrorDetail(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Op + " " + ue.Err.Error()
	}
	return err.Error()
}

// writeModelResolveError classifies err BEFORE replacing its text (the
// classifier matches on substrings), logs the original chain, and answers with
// a fixed sentence. Resolver errors can embed repo/driver text and connection
// details, so only the status survives to the client.
func writeModelResolveError(w http.ResponseWriter, err error) {
	status := statusForModelErr(err)
	log.Error("chat", "resolve model failed", "error", err)
	msg := "could not resolve model"
	switch status {
	case http.StatusNotFound:
		msg = "model or connection not found"
	case http.StatusUnauthorized:
		msg = "no API key available for this model"
	}
	handlerutil.WriteJSONError(w, status, msg)
}

// forwardMultimodal posts the request body to the given provider sub-path and
// copies the upstream response (headers + body) back to the client unchanged.
func (h *ChatHandler) forwardMultimodal(w http.ResponseWriter, r *http.Request, ctx *modelsProviderCtx, path string, body []byte) {
	url := multimodalPath(ctx.providerCfg, path)
	finalBody := handlerutil.UpdateModelInBody(body, ctx.modelInfo.Model)

	req, err := http.NewRequestWithContext(r.Context(), "POST", url, strings.NewReader(string(finalBody)))
	if err != nil {
		log.Error("chat", "build multimodal request failed", "error", upstreamErrorDetail(err), "path", path)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	req.Header.Set(constants.HeaderContentType, constants.ContentTypeJSON)
	handlerutil.SetAuthHeader(req, ctx.apiKey, ctx.providerCfg.AuthHeader, ctx.providerCfg.AuthScheme)

	resp, err := h.Client.Do(req)
	if err != nil {
		// net/http wraps transport failures as *url.Error, which repeats the
		// full upstream URL; keep that in the log.
		log.Error("chat", "multimodal upstream request failed", "error", upstreamErrorDetail(err), "path", path)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get(constants.HeaderContentType); ct != "" {
		w.Header().Set(constants.HeaderContentType, ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)

	if resp.StatusCode == http.StatusOK {
		_ = h.Repo.RecordConnectionSuccess(ctx.conn)
	}
}

// HandleImages forwards /v1/images/generations requests to upstream providers.
func (h *ChatHandler) HandleImages(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	_, ctx, err := h.resolveSingleModel(body)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	h.forwardMultimodal(w, r, ctx, "/images/generations", body)
}

// HandleAudioSpeech forwards /v1/audio/speech (TTS) requests upstream.
func (h *ChatHandler) HandleAudioSpeech(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	_, ctx, err := h.resolveSingleModel(body)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	h.forwardMultimodal(w, r, ctx, "/audio/speech", body)
}

// formValueFromBody reads one field from an in-memory multipart or URL-encoded
// form body, leaving the caller's bytes intact for forwarding.
func formValueFromBody(body []byte, contentType, key string) string {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		boundary := params["boundary"]
		if boundary == "" {
			return ""
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		for {
			part, err := mr.NextPart()
			if err != nil {
				return ""
			}
			if part.FormName() == key {
				val, _ := io.ReadAll(io.LimitReader(part, 1<<20))
				_ = part.Close()
				return string(val)
			}
			_ = part.Close()
		}
	case mediaType == "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return ""
		}
		return values.Get(key)
	default:
		return ""
	}
}

// rewriteMultipartFormField replaces one field in an in-memory multipart or
// URL-encoded body while preserving every other part byte-for-byte.
func rewriteMultipartFormField(body []byte, contentType, key, value string) ([]byte, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return body, nil
	}
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		boundary := params["boundary"]
		if boundary == "" {
			return body, nil
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if err := mw.SetBoundary(boundary); err != nil {
			return nil, err
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, err
			}
			dst, err := mw.CreatePart(part.Header)
			if err != nil {
				_ = part.Close()
				return nil, err
			}
			if part.FormName() == key {
				_, err = io.WriteString(dst, value)
			} else {
				_, err = io.Copy(dst, part)
			}
			_ = part.Close()
			if err != nil {
				return nil, err
			}
		}
		if err := mw.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	case mediaType == "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return body, nil
		}
		values.Set(key, value)
		return []byte(values.Encode()), nil
	default:
		return body, nil
	}
}

// HandleAudioTranscriptions forwards /v1/audio/transcriptions (STT) requests upstream.
func (h *ChatHandler) HandleAudioTranscriptions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	contentType := r.Header.Get(constants.HeaderContentType)
	model := formValueFromBody(body, contentType, "model")
	if model == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing model")
		return
	}
	modelInfo, err := h.resolveModel(model)
	if err != nil {
		log.Error("chat", "resolve transcription model failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "could not resolve model")
		return
	}
	_, ctx, err := h.buildProviderCtx(modelInfo)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	finalBody, err := rewriteMultipartFormField(body, contentType, "model", modelInfo.Model)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid multipart form data")
		return
	}

	url := multimodalPath(ctx.providerCfg, "/audio/transcriptions")
	req, err := http.NewRequestWithContext(r.Context(), "POST", url, bytes.NewReader(finalBody))
	if err != nil {
		log.Error("chat", "build transcription request failed", "error", upstreamErrorDetail(err))
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	if contentType != "" {
		req.Header.Set(constants.HeaderContentType, contentType)
	}
	handlerutil.SetAuthHeader(req, ctx.apiKey, ctx.providerCfg.AuthHeader, ctx.providerCfg.AuthScheme)

	resp, err := h.Client.Do(req)
	if err != nil {
		log.Error("chat", "multimodal upstream request failed", "error", upstreamErrorDetail(err))
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get(constants.HeaderContentType); ct != "" {
		w.Header().Set(constants.HeaderContentType, ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)

	if resp.StatusCode == http.StatusOK {
		_ = h.Repo.RecordConnectionSuccess(ctx.conn)
	}
}

// ---- Video endpoints (xAI Grok Imagine) ----

// HandleVideoGenerations creates an async video generation job.
// POST /v1/videos/generations
func (h *ChatHandler) HandleVideoGenerations(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	_, ctx, err := h.resolveSingleModel(body)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	h.forwardMultimodal(w, r, ctx, "/videos/generations", body)
}

// HandleVideoEdits creates an async video edit job.
// POST /v1/videos/edits
func (h *ChatHandler) HandleVideoEdits(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	_, ctx, err := h.resolveSingleModel(body)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	h.forwardMultimodal(w, r, ctx, "/videos/edits", body)
}

// HandleVideoExtensions creates an async video extension job.
// POST /v1/videos/extensions
func (h *ChatHandler) HandleVideoExtensions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteBodyReadError(w, r, err)
		return
	}
	defer func() { _ = r.Body.Close() }()

	_, ctx, err := h.resolveSingleModel(body)
	if err != nil {
		writeModelResolveError(w, err)
		return
	}
	h.forwardMultimodal(w, r, ctx, "/videos/extensions", body)
}

// HandleVideoGet polls async video job status by request ID.
// GET /v1/videos/{id}
func (h *ChatHandler) HandleVideoGet(w http.ResponseWriter, r *http.Request) {
	requestID := r.PathValue("id")
	if requestID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing video request ID")
		return
	}

	provider := r.URL.Query().Get("provider")
	if provider == "" {
		provider = "xai"
	}
	p := resolveProviderAlias(provider)

	var videoURL string
	if cfg, ok := providers.KnownProviders[p]; ok {
		if cfg.VideoURL != "" {
			videoURL = strings.TrimRight(cfg.VideoURL, "/") + "/" + requestID
		}
	}
	if videoURL == "" {
		handlerutil.WriteJSONError(w, http.StatusNotFound, fmt.Sprintf("no video endpoint for provider: %s", provider))
		return
	}

	conn, connData, err := h.getBestConnection(p, "", nil, "")
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, fmt.Sprintf("no connection for provider: %s", provider))
		return
	}
	cfg, err := h.getProviderConfig(p, connData)
	if err != nil {
		handlerutil.WriteInternalError(w, "chat", "failed to load provider config", err, "provider", p)
		return
	}
	apiKey := extractAPIKey(connData)
	if apiKey == "" {
		handlerutil.WriteJSONError(w, http.StatusUnauthorized, "no API key found")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), "GET", videoURL, nil)
	if err != nil {
		log.Error("chat", "build video status request failed", "error", upstreamErrorDetail(err))
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	handlerutil.SetAuthHeader(req, apiKey, cfg.AuthHeader, cfg.AuthScheme)

	resp, err := h.Client.Do(req)
	if err != nil {
		log.Error("chat", "video status upstream request failed", "error", upstreamErrorDetail(err), "video_id", requestID)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)

	if resp.StatusCode == http.StatusOK {
		_ = h.Repo.RecordConnectionSuccess(conn)
	}
}
