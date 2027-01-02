// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/translator"
)

func TestResolveVeniceModel(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", veniceDefaultModel},
		{"auto", veniceDefaultModel},
		{"venice-free/qwen3-coder-480b-a35b-instruct-turbo", "qwen3-coder-480b-a35b-instruct-turbo"},
		{"venice/venice-uncensored-1-2", "venice-uncensored-1-2"},
		{"veniceai/olafangensan-glm-4.7-flash-heretic", "olafangensan-glm-4.7-flash-heretic"},
		{"nvidia-nemotron-3-ultra-550b-a55b", "nvidia-nemotron-3-ultra-550b-a55b"},
	}
	for _, c := range cases {
		if got := resolveVeniceModel(c.in); got != c.want {
			t.Errorf("resolveVeniceModel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBuildVenicePayload(t *testing.T) {
	temp, topP := 0.2, 0.5
	payload := buildVenicePayload("m1", []translator.OpenAIMessage{
		{Role: "system", Content: "be brief"},
		{Role: "system", Content: "use tools"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "calling", ToolCalls: []translator.OpenAIToolCall{
			{Function: translator.OpenAIFunctionCall{Name: "lookup", Arguments: `{"q":1}`}},
		}},
		{Role: "tool", ToolCallID: "lookup", Content: "result-1"},
	}, &temp, &topP)

	if payload["modelId"] != "m1" {
		t.Errorf("modelId = %v", payload["modelId"])
	}
	if payload["systemPrompt"] != "be brief\n\nuse tools" {
		t.Errorf("systemPrompt = %q", payload["systemPrompt"])
	}
	if payload["temperature"] != 0.2 || payload["topP"] != 0.5 {
		t.Errorf("temperature/topP = %v/%v", payload["temperature"], payload["topP"])
	}
	prompt, _ := payload["prompt"].([]map[string]string)
	if len(prompt) != 3 {
		t.Fatalf("prompt has %d turns, want 3 (no system turn)", len(prompt))
	}
	if prompt[1]["role"] != "assistant" || !strings.Contains(prompt[1]["content"], `<tool_call>{"name":"lookup"`) {
		t.Errorf("assistant tool call not flattened: %v", prompt[1])
	}
	if prompt[2]["role"] != "user" || !strings.Contains(prompt[2]["content"], "result-1") {
		t.Errorf("tool result not mapped to user: %v", prompt[2])
	}

	// A prompt with no user turn still gets one, and defaults hold.
	bare := buildVenicePayload("m", []translator.OpenAIMessage{{Role: "assistant", Content: "x"}}, nil, nil)
	if bare["temperature"] != 0.7 || bare["topP"] != 0.9 {
		t.Errorf("defaults = %v/%v", bare["temperature"], bare["topP"])
	}
	if _, ok := bare["systemPrompt"]; ok {
		t.Error("systemPrompt written without a system turn")
	}
}

func TestVeniceContentDelta(t *testing.T) {
	if got, ok := veniceContentDelta([]byte(`{"kind":"content","content":"hello"}`)); !ok || got != "hello" {
		t.Errorf("content line: got %q ok=%v", got, ok)
	}
	for _, line := range []string{`{"kind":"done"}`, `not json`, `{"kind":"content","content":""}`} {
		if _, ok := veniceContentDelta([]byte(line)); ok {
			t.Errorf("%q produced a delta", line)
		}
	}
}

func TestVeniceTokenPool(t *testing.T) {
	var mints int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mints++
		if r.Header.Get("x-venice-middleface-version") == "" {
			t.Error("mint request missing the middleface version header")
		}
		_, _ = w.Write([]byte(`{"expiresAt":` + futureUnix() + `,"tokens":[{"token":"t1"},{"token":"t2"}]}`))
	}))
	defer srv.Close()
	oldURL := veniceMintURL
	veniceMintURL = srv.URL
	defer func() { veniceMintURL = oldURL }()
	venicePool.invalidate()
	defer venicePool.invalidate()

	client := srv.Client()
	for _, want := range []string{"t1", "t2"} {
		got, err := venicePool.take(context.Background(), client)
		if err != nil {
			t.Fatalf("take: %v", err)
		}
		if got != want {
			t.Errorf("take = %q, want %q", got, want)
		}
	}
	if mints != 1 {
		t.Errorf("minted %d times for one batch, want 1", mints)
	}
	// The batch is exhausted: the next take mints again.
	if _, err := venicePool.take(context.Background(), client); err != nil {
		t.Fatalf("take after exhaustion: %v", err)
	}
	if mints != 2 {
		t.Errorf("minted %d times, want 2", mints)
	}
}

func TestVeniceTokenPoolMintError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "blocked", http.StatusForbidden)
	}))
	defer srv.Close()
	oldURL := veniceMintURL
	veniceMintURL = srv.URL
	defer func() { veniceMintURL = oldURL }()
	venicePool.invalidate()
	defer venicePool.invalidate()

	_, err := venicePool.take(context.Background(), srv.Client())
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("take error = %v, want a mint HTTP 403", err)
	}
}

func TestCheckVeniceFreeAllowed(t *testing.T) {
	t.Setenv("VENICE_FREE_ENABLED", "false")
	w := httptest.NewRecorder()
	if CheckVeniceFreeAllowed(w) {
		t.Error("allowed while VENICE_FREE_ENABLED=false")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}

	t.Setenv("VENICE_FREE_ENABLED", "true")
	if !CheckVeniceFreeAllowed(httptest.NewRecorder()) {
		t.Error("refused while VENICE_FREE_ENABLED=true")
	}
}

// futureUnix is an expiry the token pool must treat as fresh.
func futureUnix() string { return fmt.Sprint(time.Now().Add(time.Hour).Unix()) }

// TestVeniceTokenPoolMintDoesNotHoldLock proves the pool lock is free while a
// mint is in flight on the network and that concurrent takes share one mint.
func TestVeniceTokenPoolMintDoesNotHoldLock(t *testing.T) {
	var mints atomic.Int32
	started := make(chan struct{}, 2)
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mints.Add(1)
		started <- struct{}{}
		<-block
		_, _ = w.Write([]byte(`{"expiresAt":` + futureUnix() + `,"tokens":[{"token":"t1"},{"token":"t2"}]}`))
	}))
	defer srv.Close()
	oldURL := veniceMintURL
	veniceMintURL = srv.URL
	defer func() { veniceMintURL = oldURL }()
	venicePool.invalidate()
	defer venicePool.invalidate()

	done := make(chan struct{}, 2)
	for range 2 {
		go func() {
			defer func() { done <- struct{}{} }()
			if _, err := venicePool.take(context.Background(), srv.Client()); err != nil {
				t.Errorf("take: %v", err)
			}
		}()
	}
	<-started // one mint request is in flight
	if !venicePool.mu.TryLock() {
		close(block)
		<-done
		<-done
		t.Fatal("take held the pool mutex across the mint network call")
	}
	venicePool.mu.Unlock()
	close(block)
	<-done
	<-done
	if got := mints.Load(); got != 1 {
		t.Errorf("minted %d times for concurrent takes, want 1", got)
	}
}
