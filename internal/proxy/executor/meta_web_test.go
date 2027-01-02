// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"context"
	"fmt"
	"strings"

	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/translator"
)

// normalizeMetaAiCookieHeader must prefix a bare ecto_1_sess value with the
// cookie name, and pass a full cookie line through untouched. This mirrors
// upstream normalizeSessionCookieHeader: only bare values (no `=`) get the
// constant name.
func TestNormalizeMetaAiCookieHeader(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bare value", "4240a308abc", "ecto_1_sess=4240a308abc"},
		{"full line", "ecto_1_sess=4240a308abc; other=x", "ecto_1_sess=4240a308abc; other=x"},
		{"whitespace only", "   ", ""},
		{"empty", "", ""},
		{"ecto1 inline", "ecto_1_sess=abc; ecto1:ABCD", "ecto_1_sess=abc; ecto1:ABCD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeMetaAiCookieHeader(tc.in); got != tc.want {
				t.Errorf("normalizeMetaAiCookieHeader(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// extractMetaAiWSAuthorization pulls the ecto1: token out of a cookie line
// that carries one, and returns "" when none is present.
func TestExtractMetaAiWSAuthorization(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"with token", "ecto_1_sess=abc; ecto1:ABCD123", "ecto1:ABCD123"},
		{"token first", "ecto1:XYZ; ecto_1_sess=abc", "ecto1:XYZ"},
		{"no token", "ecto_1_sess=abc", ""},
		{"empty", "", ""},
		{"truncated", "ecto_1_sess=abc; ecto1:", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractMetaAiWSAuthorization(tc.in); got != tc.want {
				t.Errorf("extractMetaAiWSAuthorization(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// metaAiHeisenbergRefresh replaces the input's ecto_1_sess= segment in place
// when the Heisenberg check answers with a fresh Set-Cookie. Other segments
// (including any pasted `ecto1:` WS token) ride along unchanged.
func TestMetaAiHeisenbergRefresh_UpdatesSess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Cookie"); got != "ecto_1_sess=stale; ecto1:TOK" {
			t.Errorf("upstream saw Cookie %q", got)
		}
		w.Header().Set("Set-Cookie", "ecto_1_sess=fresh; Path=/; HttpOnly")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer upstream.Close()

	client := upstream.Client()
	client.Transport = rewriteHostTransport(upstream.URL, client.Transport)

	got := metaAiHeisenbergRefresh(context.Background(), client, "ecto_1_sess=stale; ecto1:TOK")
	want := "ecto_1_sess=fresh; ecto1:TOK"
	if got != want {
		t.Errorf("metaAiHeisenbergRefresh = %q, want %q", got, want)
	}
}

// A non-200 or a body without a usable Set-Cookie leaves the input unchanged
// — the refresh is best-effort and the caller decides whether a stale cookie
// is fatal.
func TestMetaAiHeisenbergRefresh_NoSetCookieIsBestEffort(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	client := upstream.Client()
	client.Transport = rewriteHostTransport(upstream.URL, client.Transport)

	input := "ecto_1_sess=stale; ecto1:TOK"
	if got := metaAiHeisenbergRefresh(context.Background(), client, input); got != input {
		t.Errorf("metaAiHeisenbergRefresh on 503 = %q, want input unchanged %q", got, input)
	}
}

// FetchMetaAiFreshCookie caches per cookie header: the second call must not
// dial the upstream again within the TTL.
func TestFetchMetaAiFreshCookie_Caches(t *testing.T) {
	resetMetaAiTokenCacheForTest()
	defer resetMetaAiTokenCacheForTest()

	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Set-Cookie", "ecto_1_sess=fresh; Path=/")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	client := upstream.Client()
	client.Transport = rewriteHostTransport(upstream.URL, client.Transport)
	ctx := context.Background()

	first := FetchMetaAiFreshCookie(ctx, client, "ecto_1_sess=stale")
	second := FetchMetaAiFreshCookie(ctx, client, "ecto_1_sess=stale")
	if first != "ecto_1_sess=fresh" || second != "ecto_1_sess=fresh" {
		t.Errorf("first=%q second=%q, want both fresh", first, second)
	}
	if calls != 1 {
		t.Errorf("upstream saw %d calls, want 1 (cache hit on second)", calls)
	}
}

// A failed Heisenberg refresh must not be cached: one transient error would
// otherwise pin the stale cookie for the whole TTL and suppress every retry.
func TestFetchMetaAiFreshCookie_RetriesAfterFailedRefresh(t *testing.T) {
	resetMetaAiTokenCacheForTest()
	defer resetMetaAiTokenCacheForTest()

	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.Header().Set("Set-Cookie", "ecto_1_sess=fresh; Path=/")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	client := upstream.Client()
	client.Transport = rewriteHostTransport(upstream.URL, client.Transport)
	ctx := context.Background()

	if got := FetchMetaAiFreshCookie(ctx, client, "ecto_1_sess=stale"); got != "ecto_1_sess=stale" {
		t.Fatalf("first fetch = %q, want the unchanged stale cookie", got)
	}
	if got := FetchMetaAiFreshCookie(ctx, client, "ecto_1_sess=stale"); got != "ecto_1_sess=fresh" {
		t.Errorf("second fetch = %q, want a retried refresh", got)
	}
	if calls != 2 {
		t.Errorf("upstream saw %d calls, want 2 (no cache after the failed refresh)", calls)
	}
}

// The continuation cache maps a key to one meta.ai conversation. The key must
// therefore name that conversation: the normalized history prefix and the
// dispatching API key, not just the connection, model and assistant count.
// Otherwise a second client on the same connection continues (and injects its
// turn into) the first client's conversation.
func TestMetaAIContinuationCacheKeyBindsConversationAndClient(t *testing.T) {
	keyed := func(keyID string) *Request {
		return &Request{
			ConnectionID: "conn-1",
			Ctx:          context.WithValue(context.Background(), middleware.ApiKeyContextKey, &models.APIKey{ID: keyID}),
		}
	}
	conversationKey := func(req *Request, messages []translator.OpenAIMessage) string {
		_, _, lastAssistant, prefix := renderMetaAiMessages(messages)
		return metaAIContinuationCacheKey(req, "meta-web/llama", prefix, lastAssistant)
	}

	history := []translator.OpenAIMessage{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi"},
		{Role: "user", Content: "next"},
	}
	otherHistory := []translator.OpenAIMessage{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "a different answer"},
		{Role: "user", Content: "next"},
	}

	victim, attacker := keyed("key-victim"), keyed("key-attacker")
	if conversationKey(victim, history) == conversationKey(attacker, history) {
		t.Error("two API keys share a continuation key")
	}
	if conversationKey(victim, history) == conversationKey(victim, otherHistory) {
		t.Error("two different histories share a continuation key")
	}
	if first, second := conversationKey(victim, history), conversationKey(victim, history); first != second {
		t.Error("the continuation key is not stable for one conversation")
	}
}

// rewriteHostTransport redirects every request to target while keeping the
// original Host header, so tests can point metaAIGraphqlAPI at a local
// httptest server without editing the constant.
func rewriteHostTransport(target string, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &hostRewriteTransport{target: target, base: base}
}

type hostRewriteTransport struct {
	target string
	base   http.RoundTripper
}

func (t *hostRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Match on the ORIGINAL host (www.meta.ai), not the full URL: a previous
	// rewrite already swapped the URL onto the local httptest host, so the
	// URL prefix would never match again.
	if req.URL.Host != "www.meta.ai" {
		return t.base.RoundTrip(req)
	}
	parsed, err := url.Parse(t.target)
	if err != nil {
		return nil, err
	}
	clone := req.Clone(req.Context())
	clone.URL.Scheme = parsed.Scheme
	clone.URL.Host = parsed.Host
	clone.Host = parsed.Host
	return t.base.RoundTrip(clone)
}

// TestMetaAIWSChatBoundsReply streams more than the reply cap through a fake
// gateway: the per-message read limit alone leaves the total to the link
// speed and the exchange timeout.
func TestMetaAIWSChatBoundsReply(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for i := 0; i < 2; i++ { // intro + prompt
			_, _, _ = conn.ReadMessage()
		}
		value := strings.Repeat("x", 3<<20)
		frame := fmt.Sprintf(`{"type":"patch","operations":[{"op":"delta","path":"/sections/0/view_model/primitive/text","value":%q}]}`, value)
		for i := 0; i < 3; i++ {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(frame))
		}
	}))
	defer srv.Close()
	previous := metaAIWSURL
	metaAIWSURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	t.Cleanup(func() { metaAIWSURL = previous })

	result := metaAIWSChat(context.Background(), "ecto1:token", "cookie=1", "hi", "conv", "")
	if result.error == "" {
		t.Fatalf("a reply of %d bytes was accepted without an error", len(result.content))
	}
}
