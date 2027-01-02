// 9RouterX — ACP CLI lanes (devin-cli, agy-acp, opencode-acp).
//
// Minimal stdio lane: spawn the local CLI in ACP mode, initialize one session,
// forward the prompt, relay streamed text. No pools, no MCP bridge, no model
// catalogue, no UI. Credentials come from the CLI's own login on this host.
package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/acp"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/translator"
)

type acpModelMode int

const (
	acpModelInSessionNew acpModelMode = iota
	acpModelSetModel
	acpModelSetConfigOption
)

type acpLane struct {
	id            string
	binaryEnv     string
	defaultBinary string
	args          []string
	modelMode     acpModelMode
	env           []string
}

var acpLanes = map[string]acpLane{
	"devin-cli": {
		id: "devin-cli", binaryEnv: "DEVIN_CLI_PATH", defaultBinary: "devin",
		modelMode: acpModelInSessionNew,
	},
	"agy-acp": {
		id: "agy-acp", binaryEnv: "AGY_CLI_PATH", defaultBinary: "agy",
		modelMode: acpModelSetModel,
		env:       []string{"AGY_CLI_DISABLE_AUTO_UPDATE=true"},
	},
	"opencode-acp": {
		id: "opencode-acp", binaryEnv: "OPENCODE_CLI_PATH", defaultBinary: "opencode",
		modelMode: acpModelSetConfigOption,
		env:       []string{"OPENCODE_DISABLE_AUTOUPDATE=true"},
	},
}

func acpExecutor(id string) func() Executor {
	return func() Executor {
		return func(w http.ResponseWriter, req *Request) error { return forwardACP(w, req, id) }
	}
}

func forwardACP(w http.ResponseWriter, req *Request, laneID string) error {
	lane, ok := acpLanes[laneID]
	if !ok {
		return proxy.UpstreamFailure(http.StatusInternalServerError, "unknown ACP lane")
	}
	ctx := reqCtx(req)
	body, ctx, err := acpRequestBody(ctx, req)
	if err != nil {
		return proxy.UpstreamFailure(http.StatusBadRequest, "invalid ACP request body: "+err.Error())
	}
	req.Ctx = ctx

	var chat struct {
		Model    string                     `json:"model"`
		Messages []translator.OpenAIMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &chat); err != nil {
		return proxy.UpstreamFailure(http.StatusBadRequest, "invalid ACP chat body: "+err.Error())
	}
	prompt := renderACPPrompt(chat.Messages)
	if prompt == "" {
		return proxy.UpstreamFailure(http.StatusBadRequest, "ACP request has no text prompt")
	}
	model := acpModelName(laneID, req.ModelName, chat.Model)

	if req.IsStream {
		return acpStream(w, req, lane, model, prompt)
	}

	var out strings.Builder
	if _, err := runACPTurn(ctx, lane, model, prompt, func(text string) { out.WriteString(text) }); err != nil {
		log.Error("executor", "acp turn failed", "lane", laneID, "error", err)
		return proxy.UpstreamFailure(http.StatusBadGateway, "ACP turn failed")
	}
	payload, _ := json.Marshal(map[string]any{
		"id":      "chatcmpl-acp",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": out.String()},
			"finish_reason": "stop",
		}},
	})
	return jsonResponse(ctx, w, bytes.NewReader(payload), req.TranslateResp, req.ResponseBuf)
}

func acpStream(w http.ResponseWriter, req *Request, lane acpLane, model, prompt string) error {
	ctx, cancel := context.WithCancel(reqCtx(req))
	defer cancel()
	pr, pw := io.Pipe()
	// Close the read end when the stream returns early (client gone, write
	// error): pending pw writes then fail with ErrClosedPipe instead of
	// blocking the turn goroutine forever.
	defer func() { _ = pr.Close() }()
	go func() {
		defer func() { _ = pw.Close() }()
		first := true
		var writeMu sync.Mutex
		var writeErr error
		_, err := runACPTurn(ctx, lane, model, prompt, func(text string) {
			if text == "" {
				return
			}
			writeMu.Lock()
			defer writeMu.Unlock()
			if writeErr != nil {
				return
			}
			if writeErr = writeACPChunk(pw, model, text, &first, nil); writeErr != nil {
				cancel()
			}
		})
		writeMu.Lock()
		defer writeMu.Unlock()
		if writeErr != nil {
			_ = pw.CloseWithError(writeErr)
			return
		}
		if err != nil {
			log.Error("executor", "acp stream turn failed", "lane", lane.id, "error", err)
			_ = writeACPChunk(pw, model, "\n[ACP turn failed]", &first, nil)
		}
		_ = writeACPChunk(pw, model, "", &first, "stop")
		_, _ = io.WriteString(pw, "data: [DONE]\n\n")
	}()
	return execSSEStream(w, pr, req)
}

func writeACPChunk(w io.Writer, model, content string, first *bool, finish any) error {
	delta := map[string]any{}
	if *first {
		delta["role"] = "assistant"
		*first = false
	}
	if content != "" {
		delta["content"] = content
	}
	return writeSSE(w, map[string]any{
		"id":      "chatcmpl-acp",
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finish,
		}},
	})
}

func acpRequestBody(ctx context.Context, req *Request) ([]byte, context.Context, error) {
	body := req.Body
	if req.ClaudeClient {
		translated, err := translator.TranslateClaudeToOpenAI(body)
		if err != nil {
			return nil, ctx, err
		}
		body = translated
	}
	if translator.IsResponsesClient(ctx) {
		converted, err := translator.ResponsesToChatRequest(body)
		if err != nil {
			return nil, ctx, err
		}
		body = converted.Body
		ctx = translator.WithResponsesBridge(ctx)
	}
	return body, ctx, nil
}

func acpModelName(laneID, routed, requested string) string {
	model := strings.TrimSpace(routed)
	if model == "" {
		model = strings.TrimSpace(requested)
	}
	for _, prefix := range []string{
		laneID + "/", "devin-cli/", "dv/", "agy-acp/", "agcpy/", "opencode-acp/", "ocacp/",
	} {
		model = strings.TrimPrefix(model, prefix)
	}
	return model
}

func renderACPPrompt(messages []translator.OpenAIMessage) string {
	var b strings.Builder
	for _, m := range messages {
		role := strings.TrimSpace(m.Role)
		if role == "" {
			role = "user"
		}
		text := acpContentText(m.Content)
		if len(m.ToolCalls) > 0 {
			if calls, err := json.Marshal(m.ToolCalls); err == nil {
				text = strings.TrimSpace(text + "\n[tool_calls] " + string(calls))
			}
		}
		if m.ToolCallID != "" {
			text = strings.TrimSpace(text + "\n[tool_call_id] " + m.ToolCallID)
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", role, text, role)
	}
	return strings.TrimSpace(b.String())
}

func acpContentText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				if s, ok := m["text"].(string); ok && s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if s, ok := t["text"].(string); ok {
			return s
		}
	}
	return ""
}

func acpWorkdir() string {
	if dir := strings.TrimSpace(os.Getenv("ACP_WORKDIR")); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "9routerx-acp")
}

func acpPermissionMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ACP_PERMISSION_MODE"))) {
	case "allow", "auto", "yes":
		return "allow"
	default:
		return "reject"
	}
}

func acpPermissionHandler(mode string) acp.RequestHandler {
	return func(method string, params json.RawMessage) (any, *acp.RPCError) {
		if method != "session/request_permission" {
			return nil, &acp.RPCError{Code: acp.RPCMethodNotFound, Message: "method not supported: " + method}
		}
		var p struct {
			Options []struct {
				OptionID string `json:"optionId"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		if err := json.Unmarshal(params, &p); err != nil || len(p.Options) == 0 {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		want := "reject"
		if mode == "allow" {
			want = "allow"
		}
		for _, opt := range p.Options {
			if strings.Contains(strings.ToLower(opt.Kind), want) {
				return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": opt.OptionID}}, nil
			}
		}
		if mode == "allow" {
			return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": p.Options[0].OptionID}}, nil
		}
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
	}
}

func runACPTurn(ctx context.Context, lane acpLane, model, prompt string, onText func(string)) (string, error) {
	workdir := acpWorkdir()
	if err := os.MkdirAll(workdir, 0o700); err != nil {
		return "", fmt.Errorf("acp workdir: %w", err)
	}
	binary := strings.TrimSpace(os.Getenv(lane.binaryEnv))
	if binary == "" {
		binary = lane.defaultBinary
	}
	args := lane.args
	if len(args) == 0 {
		args = []string{"acp"}
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workdir
	cmd.Env = append(os.Environ(), lane.env...)
	client, err := acp.Start(cmd)
	if err != nil {
		return "", err
	}
	defer client.Close()
	client.SetRequestHandler(acpPermissionHandler(acpPermissionMode()))

	if _, err := client.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "9routerx", "version": "1"},
	}); err != nil {
		return "", fmt.Errorf("acp initialize: %w", err)
	}

	newParams := map[string]any{"cwd": workdir, "mcpServers": []any{}}
	if lane.modelMode == acpModelInSessionNew && model != "" {
		newParams["model"] = model
	}
	raw, err := client.Call(ctx, "session/new", newParams)
	if err != nil {
		return "", fmt.Errorf("acp session/new: %w", err)
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || session.SessionID == "" {
		return "", errors.New("acp session/new returned no sessionId")
	}

	if model != "" && lane.modelMode != acpModelInSessionNew {
		var method string
		var params map[string]any
		switch lane.modelMode {
		case acpModelSetModel:
			method = "session/set_model"
			params = map[string]any{"sessionId": session.SessionID, "modelId": model}
		case acpModelSetConfigOption:
			method = "session/set_config_option"
			params = map[string]any{"sessionId": session.SessionID, "configId": "model", "value": model}
		}
		if method != "" {
			if _, err := client.Call(ctx, method, params); err != nil {
				var rpcErr *acp.RPCError
				if errors.As(err, &rpcErr) {
					switch rpcErr.Code {
					case acp.RPCMethodNotFound:
						// Older CLI: no model selector. Continue with its default.
					case acp.RPCInvalidParams:
						return "", fmt.Errorf("acp model %q not accepted by %s", model, lane.id)
					default:
						return "", fmt.Errorf("acp %s: %w", method, err)
					}
				} else {
					return "", fmt.Errorf("acp %s: %w", method, err)
				}
			}
		}
	}

	var streamed strings.Builder
	type promptResult struct {
		raw json.RawMessage
		err error
	}
	resultCh := make(chan promptResult, 1)
	go func() {
		r, err := client.Call(ctx, "session/prompt", map[string]any{
			"sessionId": session.SessionID,
			"prompt":    []any{map[string]any{"type": "text", "text": prompt}},
		})
		resultCh <- promptResult{raw: r, err: err}
	}()

	var agentErr string
	handle := func(n acp.Notification) {
		if n.Method != "session/update" && n.Method != "$/update" {
			return
		}
		kind, text, _, err := acp.ParseUpdate(n.Params)
		if err != nil {
			return
		}
		switch kind {
		case acp.UpdateText:
			if text != "" {
				streamed.WriteString(text)
				if onText != nil {
					onText(text)
				}
			}
		case acp.UpdateError:
			agentErr = text
		}
	}

	for {
		select {
		case n := <-client.Notifications():
			handle(n)
		case res := <-resultCh:
			for {
				select {
				case n := <-client.Notifications():
					handle(n)
					continue
				default:
				}
				break
			}
			if res.err != nil {
				return streamed.String(), res.err
			}
			finalText, stop := acp.FinalResult(res.raw)
			if streamed.Len() == 0 && finalText != "" {
				streamed.WriteString(finalText)
				if onText != nil {
					onText(finalText)
				}
			}
			if streamed.Len() == 0 && agentErr != "" {
				return "", errors.New(agentErr)
			}
			if stop == "refusal" && streamed.Len() == 0 {
				return "", errors.New("acp agent refused the prompt")
			}
			return streamed.String(), nil
		case <-client.Done():
			return streamed.String(), client.ProcessError()
		case <-ctx.Done():
			return streamed.String(), ctx.Err()
		}
	}
}
