package executor

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/providers/freemilk"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/proxy/oauth"
)

var freeMilk = freeMilkService{apiBase: freemilk.APIBase, chatBase: freemilk.ChatBase}

type freeMilkService struct {
	apiBase, chatBase string
	cache             freeMilkCache
}

func freeMilkExecutor() Executor {
	if !freemilk.Enabled() {
		return nil
	}
	return freeMilk.forward
}

// The catalog is authoritative for modes. A seed alone cannot authorize chat.
func (s *freeMilkService) forward(w http.ResponseWriter, req *Request) error {
	if !freemilk.Enabled() {
		return proxy.UpstreamFailure(http.StatusForbidden, freemilk.ErrDisabled.Error())
	}
	var input freeMilkBody
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return proxy.UpstreamFailure(http.StatusBadRequest, "freemilk: permintaan tidak valid")
	}
	if req.ModelName != "" {
		input.Model = req.ModelName
	}
	if input.Model == "" || len(input.Messages) == 0 {
		return proxy.UpstreamFailure(http.StatusBadRequest, "freemilk: model dan messages wajib diisi")
	}
	client := freemilk.Client{HTTP: req.Client, BaseURL: s.apiBase}
	device, _ := req.ConnData["deviceId"].(string)
	cred := freemilk.Credential{AccessToken: req.APIKey, DeviceID: device}
	resp, err := s.attempt(req, client, cred, input)
	var up *freemilk.UpstreamError
	if errors.As(err, &up) && up.Status == http.StatusUnauthorized {
		cred, err = refreshFreeMilk(req, client)
		if err == nil {
			resp, err = s.attempt(req, client, cred, input)
		}
	}
	if err != nil {
		return freeMilkFailure(err)
	}
	defer func() { _ = resp.Body.Close() }()
	forwardUpstreamResponseHeaders(w, resp.Header)
	if !req.IsStream {
		return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
	}
	timeout := proxy.ResolveStallTimeoutForProviderModel(req.Config, req.Provider, input.Model)
	reader := proxy.NewStallReaderWithContext(req.Ctx, resp.Body, timeout, "freemilk")
	defer func() { _ = reader.Close() }()
	return execSSEStream(w, reader, req)
}

func freeMilkFailure(err error) error {
	var upstream *freemilk.UpstreamError
	if errors.As(err, &upstream) {
		return proxy.UpstreamFailure(upstream.Status, upstream.Message)
	}
	if errors.Is(err, freemilk.ErrDisabled) {
		return proxy.UpstreamFailure(403, freemilk.ErrDisabled.Error())
	}
	return err
}

type freeMilkBody struct {
	Model      string         `json:"model"`
	Messages   jsontext.Value `json:"messages"`
	Tools      jsontext.Value `json:"tools,omitempty"`
	ToolChoice jsontext.Value `json:"tool_choice,omitempty"`
	Effort     string         `json:"reasoning_effort,omitempty"`
	Stream     bool           `json:"stream"`
	Options    struct {
		Usage bool `json:"include_usage"`
	} `json:"stream_options"`
	MaxTokens int `json:"max_tokens"`
}

func (b freeMilkBody) build(reasoning bool) ([]byte, error) {
	b.Stream, b.Options.Usage, b.MaxTokens = true, true, 128000
	b.Effort = strings.ToLower(strings.TrimSpace(b.Effort))
	if !reasoning {
		b.Effort = ""
	} else {
		switch b.Effort {
		case "low", "medium", "high":
		default:
			b.Effort = "high"
		}
	}
	return json.Marshal(b)
}

func (s *freeMilkService) attempt(req *Request, client freemilk.Client, cred freemilk.Credential, b freeMilkBody) (*http.Response, error) {
	ctx := reqCtx(req)
	catalog, err := s.cache.catalog(ctx, client, req.ConnectionID, cred)
	if err != nil {
		return nil, fmt.Errorf("freemilk catalog: %w", err)
	}
	var selected freemilk.Model
	for _, model := range catalog {
		if model.ID == b.Model {
			selected = model
			break
		}
	}
	if selected.Mode == "" {
		return nil, proxy.UpstreamFailure(http.StatusBadRequest, fmt.Sprintf("freemilk: mode untuk %s tidak ditemukan di katalog akun", b.Model))
	}
	body, err := b.build(selected.Reasoning)
	if err != nil {
		return nil, fmt.Errorf("encode freemilk chat: %w", err)
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, s.chatBase+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("prepare freemilk chat: %w", err)
	}
	post.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	post.Header.Set("X-Milq-Mode", selected.Mode)
	post.Header.Set("Content-Type", "application/json")
	post.Header.Set("Accept", "text/event-stream")
	post.Header.Set("Accept-Language", "en-US,en")
	post.Header.Set("User-Agent", freemilk.UserAgent)
	return client.Do(post)
}

// Refresh serializes token rotation and rechecks the stored token under the
// same per-connection lock as the rest of the gateway. Keep unrelated data.
func refreshFreeMilk(req *Request, client freemilk.Client) (freemilk.Credential, error) {
	if req.ConnectionID == "" || req.Connections == nil {
		return freemilk.Credential{}, freemilk.Classify(401, nil)
	}
	var fresh freemilk.Credential
	err := oauth.WithRefreshLock(req.ConnectionID, func() error {
		if err := reqCtx(req).Err(); err != nil {
			return err
		}
		conn, err := req.Connections.GetProviderConnectionByID(req.ConnectionID)
		if err != nil {
			return fmt.Errorf("load freemilk connection: %w", err)
		}
		if conn == nil || conn.Provider != "freemilk" || conn.IsActive == 0 {
			return freemilk.Classify(401, nil)
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(conn.Data), &data); err != nil {
			return errors.New("invalid freemilk connection")
		}
		fresh.AccessToken, _ = data["accessToken"].(string)
		fresh.RefreshToken, _ = data["refreshToken"].(string)
		psd, _ := data["providerSpecificData"].(map[string]any)
		fresh.DeviceID, _ = psd["deviceId"].(string)
		if fresh.AccessToken != "" && fresh.AccessToken != req.APIKey {
			return nil
		}
		fresh, err = client.Refresh(reqCtx(req), fresh)
		if err != nil {
			return fmt.Errorf("refresh freemilk: %w", err)
		}
		data["apiKey"], data["accessToken"], data["refreshToken"] = fresh.AccessToken, fresh.AccessToken, fresh.RefreshToken
		delete(data, "expiresAt")
		if !fresh.ExpiresAt.IsZero() {
			data["expiresAt"] = fresh.ExpiresAt.Format(time.RFC3339)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return fmt.Errorf("encode refreshed freemilk account: %w", err)
		}
		return req.Connections.UpdateConnectionData(req.ConnectionID, string(raw))
	})
	return fresh, err
}
