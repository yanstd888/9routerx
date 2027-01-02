package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/proxy"
)

func TestUdioHelpers(t *testing.T) {
	if got := udioGenerateURL(""); got != "https://www.udio.com/api/generate-proxy" {
		t.Fatalf("default URL = %q", got)
	}
	base := "http://127.0.0.1:1234/api/generate-proxy"
	if got := udioStatusURL(base, []string{"a", "b"}); got != "http://127.0.0.1:1234/api/songs?songIds=a%2Cb" {
		t.Fatalf("status URL = %q", got)
	}
	if got := udioResolveAudio(base, "/audio/song.mp3"); got != "http://127.0.0.1:1234/audio/song.mp3" {
		t.Fatalf("audio URL = %q", got)
	}
	if got := udioCookie(&chat.ConnectionData{ProviderSpecificData: map[string]any{"cookie": "session=abc"}}); got != "session=abc" {
		t.Fatalf("cookie = %q", got)
	}
}

func TestUdioDownloadBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/song.mp3" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("udio-bytes"))
	}))
	defer server.Close()
	ctx := proxy.WithAllowLoopback(context.Background())
	data, err := udioDownload(ctx, server.Client(), server.URL+"/audio/song.mp3")
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if string(data) != "udio-bytes" {
		t.Fatalf("audio = %q", data)
	}
}

func TestUdioRedirectStaysGuarded(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("audio"))
	})
	mux.HandleFunc("/metadata", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx := proxy.WithAllowLoopback(context.Background())
	get := func(path string) (*http.Response, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		return udioDo(server.Client(), request)
	}
	resp, err := get("/start")
	if err != nil {
		t.Fatalf("loopback redirect: %v", err)
	}
	_ = resp.Body.Close()
	_, err = get("/metadata")
	if err == nil || !errors.Is(err, errUdioBlocked) {
		t.Fatalf("metadata redirect error = %v, want %v", err, errUdioBlocked)
	}
}

func TestUdioCookieAndBlockedURL(t *testing.T) {
	if got := udioCookie(nil); got != "" {
		t.Fatalf("nil cookie = %q", got)
	}
	_, err := udioGuardURL(context.Background(), "http://169.254.169.254/latest/meta-data")
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("metadata endpoint error = %v", err)
	}
}

// TestUdioHandlerHonorsDeadline stalls one upstream call and checks the
// handler still returns once udioDeadline expires: the deadline must bound
// the generate POST and the poll GET, not just the poll loop condition.
func TestUdioHandlerHonorsDeadline(t *testing.T) {
	oldDeadline := udioDeadline
	udioDeadline = 100 * time.Millisecond
	t.Cleanup(func() { udioDeadline = oldDeadline })

	stall := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			_, _ = w.Write([]byte(`{"track_ids":["a"]}`))
		}
	}
	for _, stallOn := range []string{"/api/generate-proxy", "/api/songs"} {
		t.Run(stallOn, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case stallOn:
					stall(w, r)
				case "/api/generate-proxy":
					_, _ = w.Write([]byte(`{"track_ids":["a"]}`))
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			h := &MediaHandler{ChatH: &chat.ChatHandler{Client: server.Client()}}
			req := httptest.NewRequest(http.MethodPost, "/v1/music/generations", strings.NewReader(`{}`))
			rec := httptest.NewRecorder()
			start := time.Now()
			h.handleUdioMusic(rec, req, MusicGenerationRequest{Prompt: "test"}, "session=abc", server.URL+"/api/generate-proxy", nil)
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("handler took %v, want it bounded by udioDeadline", elapsed)
			}
			if rec.Code == http.StatusOK {
				t.Fatalf("status = %d, want an error once the deadline expires", rec.Code)
			}
		})
	}
}
