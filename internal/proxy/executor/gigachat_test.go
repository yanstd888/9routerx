package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/providers"
)

func TestForwardGigaChatExchangesAndCachesToken(t *testing.T) {
	basic := fmt.Sprintf("client-%d:secret", time.Now().UnixNano())
	tokenCalls := 0
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls++
		if got := r.Header.Get("Authorization"); got != "Basic "+basic {
			t.Errorf("token auth = %q", got)
		}
		if r.Header.Get("RqUID") == "" {
			t.Error("missing RqUID")
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "scope=GIGACHAT_API_PERS") {
			t.Errorf("token body = %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"giga-short-token","expires_at":%d}`, time.Now().Add(time.Hour).UnixMilli())
	}))
	defer authServer.Close()

	chatCalls := 0
	chatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatCalls++
		if got := r.Header.Get("Authorization"); got != "Bearer giga-short-token" {
			t.Errorf("chat auth = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"GigaChat-2-Pro","choices":[{"index":0,"message":{"role":"assistant","content":"giga-ok"},"finish_reason":"stop"}]}`))
	}))
	defer chatServer.Close()

	req := &Request{
		Ctx: context.Background(), APIKey: basic, Client: chatServer.Client(),
		Body:     []byte(`{"model":"GigaChat-2-Pro","messages":[{"role":"user","content":"hi"}]}`),
		ConnData: map[string]any{"authUrl": authServer.URL},
		Config: &providers.ProviderConfig{
			BaseURL:    chatServer.URL,
			AuthHeader: "Authorization",
			AuthScheme: "bearer",
			Format:     providers.FormatOpenAI,
		},
	}
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		if err := ForwardGigaChat(rec, req); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if !strings.Contains(rec.Body.String(), "giga-ok") {
			t.Fatalf("call %d body = %s", i, rec.Body.String())
		}
	}
	if tokenCalls != 1 {
		t.Errorf("token calls = %d, want 1", tokenCalls)
	}
	if chatCalls != 2 {
		t.Errorf("chat calls = %d, want 2", chatCalls)
	}
}

func TestGigachatAccessDoesNotSerializeDifferentKeys(t *testing.T) {
	slowBasic := fmt.Sprintf("triage-297-slow-%d", time.Now().UnixNano())
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseSlow := func() { releaseOnce.Do(func() { close(release) }) }
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Basic "+slowBasic {
			close(entered)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"giga-parallel-token","expires_at":%d}`, time.Now().Add(time.Hour).UnixMilli())
	}))
	defer authServer.Close()
	defer releaseSlow()

	slowDone := make(chan error, 1)
	go func() {
		_, err := gigachatAccess(context.Background(), &Request{
			Ctx: context.Background(), APIKey: slowBasic, Client: authServer.Client(),
			ConnData: map[string]any{"authUrl": authServer.URL},
		}, slowBasic)
		slowDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("slow token exchange never started")
	}

	fastBasic := fmt.Sprintf("triage-297-fast-%d", time.Now().UnixNano())
	fastDone := make(chan error, 1)
	go func() {
		_, err := gigachatAccess(context.Background(), &Request{
			Ctx: context.Background(), APIKey: fastBasic, Client: authServer.Client(),
			ConnData: map[string]any{"authUrl": authServer.URL},
		}, fastBasic)
		fastDone <- err
	}()
	select {
	case err := <-fastDone:
		if err != nil {
			t.Fatalf("fast exchange failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("gigachatAccess for a different key blocked by an in-flight token exchange")
	}

	releaseSlow()
	if err := <-slowDone; err != nil {
		t.Fatalf("slow exchange failed: %v", err)
	}
}

func TestGigachatAccessCollapsesConcurrentExchanges(t *testing.T) {
	basic := fmt.Sprintf("triage-804-same-key-%d", time.Now().UnixNano())
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"giga-collapsed-token","expires_at":%d}`, time.Now().Add(time.Hour).UnixMilli())
	}))
	defer authServer.Close()

	const waiters = 8
	var wg sync.WaitGroup
	errs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := gigachatAccess(context.Background(), &Request{
				Ctx: context.Background(), APIKey: basic, Client: authServer.Client(),
				ConnData: map[string]any{"authUrl": authServer.URL},
			}, basic)
			errs <- err
		}()
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("token exchange never started")
	}
	// Wait until every waiter has either joined the flight or (in the broken
	// fan-out) reached the token endpoint, so the count is not timing-based.
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < waiters && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent exchange failed: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("token exchanges = %d, want 1 (same-key burst must collapse)", got)
	}
}
