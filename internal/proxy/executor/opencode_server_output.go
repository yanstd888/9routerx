package executor

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/translator"
)

func opencodeServerPump(ctx context.Context, state *opencodeServerStreamState, sub *opencodeServerSubscription, sessionID string) error {
	assistantID := ""
	// message.part.delta and message.part.updated describe the same growing
	// part, so both feed one progress record: streamed counts delta payloads,
	// full the last updated snapshot. Only text past their max is new.
	progress := map[string]*opencodeServerPartProgress{}
	part := func(id string) *opencodeServerPartProgress {
		p := progress[id]
		if p == nil {
			p = &opencodeServerPartProgress{}
			progress[id] = p
		}
		return p
	}
	toolDeltas := map[string]string{}
	toolDone := map[string]bool{}
	var tokens opencodeServerTokenCounts
	hasTokens := false
	flushTools := func() error {
		for partID, text := range toolDeltas {
			delete(toolDeltas, partID)
			toolDone[partID] = true
			if err := opencodeServerEmitToolText(state, text); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sub.bus.done:
			return state.failure(fmt.Errorf("event stream closed: %w", sub.bus.err))
		case event, ok := <-sub.ch:
			if !ok {
				return state.failure(errors.New("event stream closed"))
			}
			// The event bus is shared by every request on one OpenCode server,
			// so an error that names another session is that client's failure:
			// relaying it here would abort this stream and leak its text. A
			// session-less error is a bus-level failure and still aborts.
			if event.Type == "session.error" {
				if event.SessionID != "" && event.SessionID != sessionID {
					continue
				}
				return state.failure(fmt.Errorf("%s", event.Error))
			}
			if event.Type == "server.connected" || event.SessionID != sessionID {
				continue
			}
			if event.Type == "message.updated" {
				if event.Role != "assistant" {
					continue
				}
				if assistantID == "" {
					assistantID = event.MessageID
				}
				if event.HasTokens {
					tokens, hasTokens = event.Tokens, true
				}
				continue
			}
			if assistantID == "" || (event.MessageID != "" && event.MessageID != assistantID) {
				continue
			}
			if event.HasTokens {
				tokens, hasTokens = event.Tokens, true
			}
			switch event.Type {
			case "message.part.delta":
				if event.Kind == "tool" {
					if !toolDone[event.PartID] {
						toolDeltas[event.PartID] += event.Delta
					}
					continue
				}
				if text := part(event.PartID).delta(event.Delta); text != "" {
					if err := opencodeServerEmitDelta(state, event.Kind, text); err != nil {
						return err
					}
				}
			case "message.part.updated":
				if event.Kind == "tool" {
					delete(toolDeltas, event.PartID)
					if event.Text != "" && !toolDone[event.PartID] {
						toolDone[event.PartID] = true
						if err := opencodeServerEmitToolText(state, event.Text); err != nil {
							return err
						}
					}
					continue
				}
				text := event.Text
				if event.Kind == "reasoning" {
					text = event.Reasoning
				}
				if text := part(event.PartID).snapshot(text); text != "" {
					if err := opencodeServerEmitDelta(state, event.Kind, text); err != nil {
						return err
					}
				}
			case "session.idle":
				if err := flushTools(); err != nil {
					return err
				}
				if hasTokens {
					if err := state.usage(tokens); err != nil {
						return err
					}
				}
				if state.responses != nil {
					for _, frame := range state.responses.flush() {
						if err := state.write([]byte(translator.FormatResponsesSSE(frame))); err != nil {
							return err
						}
					}
					return nil
				}
				return state.write([]byte("data: [DONE]\n\n"))
			}
		}
	}
}

// opencodeServerPartProgress tracks how much of one part the client already
// has. A delta advances streamed; an updated snapshot reports full. Both
// describe the same growing text, so anything at or below their max is a
// replay that must not be sent twice.
type opencodeServerPartProgress struct {
	streamed int
	full     int
}

// delta returns the portion of a delta payload not covered by a snapshot.
func (p *opencodeServerPartProgress) delta(text string) string {
	start := p.streamed
	p.streamed += len(text)
	if skip := p.full - start; skip > 0 {
		if skip >= len(text) {
			return ""
		}
		return text[skip:]
	}
	return text
}

// snapshot returns the portion of a full part text not already forwarded.
func (p *opencodeServerPartProgress) snapshot(text string) string {
	covered := p.streamed
	if p.full > covered {
		covered = p.full
	}
	if len(text) <= covered {
		return ""
	}
	p.full = len(text)
	return text[covered:]
}

func opencodeServerEmitDelta(state *opencodeServerStreamState, kind, text string) error {
	delta := translator.OpenAIDelta{Content: text}
	if kind == "reasoning" {
		delta, delta.Content = translator.OpenAIDelta{ReasoningContent: text}, ""
	}
	return state.feed(&translator.OpenAIChunk{
		ID: state.id, Model: state.model,
		Choices: []translator.OpenAIChoice{{Index: 0, Delta: delta}},
	})
}

func opencodeServerEmitToolText(state *opencodeServerStreamState, text string) error {
	clean, calls := opencodeServerExtractCalls(text)
	for _, call := range calls {
		idx := state.toolIndex
		state.toolIndex++
		delta := translator.OpenAIDelta{ToolCalls: []translator.OpenAIToolCallStream{{
			Index: &idx, ID: call.ID, Type: "function",
			Function: &translator.OpenAIFunctionStream{Name: call.Function.Name, Arguments: call.Function.Arguments},
		}}}
		if err := state.feed(&translator.OpenAIChunk{
			ID: state.id, Model: state.model,
			Choices: []translator.OpenAIChoice{{Index: 0, Delta: delta}},
		}); err != nil {
			return err
		}
	}
	if clean != "" {
		return opencodeServerEmitDelta(state, "text", clean)
	}
	return nil
}

// opencodeServerAnswer folds the blocking message into one chat.completion.
func opencodeServerAnswer(ctx context.Context, w http.ResponseWriter, req *Request, result opencodeServerMessageResponse, model string) error {
	var text, reasoning strings.Builder
	var calls []translator.OpenAIToolCall
	for _, part := range result.Parts {
		switch part.Type {
		case "text":
			clean, found := opencodeServerExtractCalls(part.Text)
			text.WriteString(clean)
			calls = append(calls, found...)
		case "reasoning":
			reasoning.WriteString(part.Text)
		case "tool":
			clean, found := opencodeServerExtractCalls(part.Text)
			text.WriteString(clean)
			calls = append(calls, found...)
		}
	}
	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	internalUsage := result.Info.Tokens.internalUsage()
	if internalUsage != nil {
		translator.SetUsage(ctx, internalUsage)
	}
	usage := result.Info.Tokens.chatUsage()
	response := map[string]any{
		"id":      "ocs-" + result.Info.ID,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index": 0,
			"message": map[string]any{
				"role":              "assistant",
				"content":           text.String(),
				"reasoning_content": reasoning.String(),
				"tool_calls":        calls,
			},
			"finish_reason": finish,
		}},
		"usage": usage,
	}
	body, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("encode OpenCode completion: %w", err)
	}
	if req.ResponseBuf != nil {
		if _, err := req.ResponseBuf.Write(body); err != nil {
			return fmt.Errorf("capture OpenCode completion: %w", err)
		}
	}
	if translator.IsResponsesClient(ctx) {
		return jsonResponseAsResponses(ctx, w, body)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, err = w.Write(body)
	return err
}
