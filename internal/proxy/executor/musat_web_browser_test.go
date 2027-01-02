// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
// Ported from github.com/decolua/9router open-sse (MIT), muse-web executor (1742745).
package executor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	json "encoding/json/v2"

	"github.com/chromedp/chromedp"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// TestMusatResolveImageRefCapsClientSuppliedBody pins the read cap on the
// image fetcher: the ref comes from the client, so the server behind it is the
// client's too, and it must not be able to make the gateway buffer without
// bound. Without the cap this reads the whole body and returns an image.
func TestMusatResolveImageRefCapsClientSuppliedBody(t *testing.T) {
	const overshoot = 1 << 20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		chunk := make([]byte, 64<<10)
		for sent := 0; sent < constants.MaxUpstreamBodyBytes+overshoot; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	resolved, err := musatResolveImageRef(context.Background(), srv.URL+"/huge.png")
	if err == nil {
		t.Fatalf("oversized image ref must be refused, got image %d bytes", len(resolved.B64))
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error should name the size condition, got %v", err)
	}
}

// TestMusatResolveImageRefRefusesPrivateTargets pins the SSRF guard on the
// image fetcher: the ref URL is client-supplied, so a loopback target must be
// refused unless the caller explicitly allows loopback (tests, local setups).
func TestMusatResolveImageRefRefusesPrivateTargets(t *testing.T) {
	// The executor TestMain opens private networking for unrelated tests;
	// this one pins the guard's real default.
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()

	if _, err := musatResolveImageRef(context.Background(), srv.URL+"/i.png"); err == nil {
		t.Fatal("loopback image ref must be refused by the SSRF guard")
	}
	img, err := musatResolveImageRef(proxy.WithAllowLoopback(context.Background()), srv.URL+"/i.png")
	if err != nil {
		t.Fatalf("loopback allowed: %v", err)
	}
	if img == nil || img.B64 == "" || img.Mime != "image/png" {
		t.Fatalf("loopback allowed: got %+v", img)
	}
}

// TestFlattenMessagesParity pins prompt.js: single user turn verbatim, richer
// histories with role headers and the [Instruction] suffix, image refs
// collected in order, and the same text extraction for messageTurns.
func TestFlattenMessagesParity(t *testing.T) {
	tests := []struct {
		name   string
		msgs   []musatPromptMessage
		want   string
		images []string
	}{
		{
			name: "empty history",
			msgs: nil,
			want: "",
		},
		{
			name: "lone user turn is verbatim",
			msgs: []musatPromptMessage{{Role: "user", Content: "hello"}},
			want: "hello",
		},
		{
			name: "lone user turn with empty role defaults to user",
			msgs: []musatPromptMessage{{Content: "hello"}},
			want: "hello",
		},
		{
			name: "system and user get headers plus instruction",
			msgs: []musatPromptMessage{
				{Role: "system", Content: "be terse"},
				{Role: "user", Content: "hi"},
			},
			want: "[System]\nbe terse\n\n[User]\nhi\n\n[Instruction]\n" +
				"Continue the conversation above and reply as the Assistant to the last " +
				"User message. Output only the reply.",
		},
		{
			name: "developer maps to System and tool keeps its label",
			msgs: []musatPromptMessage{
				{Role: "developer", Content: "rules"},
				{Role: "tool", Content: "result"},
			},
			want: "[System]\nrules\n\n[Tool]\nresult\n\n[Instruction]\n" +
				"Continue the conversation above and reply as the Assistant to the last " +
				"User message. Output only the reply.",
		},
		{
			name: "unknown role falls back to raw name",
			msgs: []musatPromptMessage{
				{Role: "critic", Content: "hm"},
				{Role: "assistant", Content: "ok"},
			},
			want: "[critic]\nhm\n\n[Assistant]\nok\n\n[Instruction]\n" +
				"Continue the conversation above and reply as the Assistant to the last " +
				"User message. Output only the reply.",
		},
		{
			name: "array content joins text parts and collects images in order",
			msgs: []musatPromptMessage{{Role: "user", Content: []any{
				map[string]any{"type": "text", "text": "one"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,aaa"}},
				map[string]any{"type": "input_text", "text": "two"},
				map[string]any{"type": "input_image", "image_url": "https://example.test/i.jpg"},
				map[string]any{"type": "output_text", "text": ""},
			}}},
			want:   "one\ntwo",
			images: []string{"data:image/png;base64,aaa", "https://example.test/i.jpg"},
		},
		{
			name: "null and non-array content are skipped",
			msgs: []musatPromptMessage{
				{Role: "user", Content: nil},
				{Role: "assistant", Content: map[string]any{"type": "text"}},
				{Role: "user", Content: "kept"},
			},
			want: "kept",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, images := flattenMessages(tc.msgs)
			if got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
			if len(tc.images) == 0 {
				if len(images) != 0 {
					t.Errorf("images = %v, want none", images)
				}
			} else if !slices.Equal(images, tc.images) {
				t.Errorf("images = %v, want %v", images, tc.images)
			}
		})
	}

	// Decoding the same shapes from JSON proves the `any` content field keeps
	// the upstream part types.
	var decoded []musatPromptMessage
	raw := `[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"data:image/png;base64,xx"}}]}]`
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	text, images := flattenMessages(decoded)
	if text != "hi" || !slices.Equal(images, []string{"data:image/png;base64,xx"}) {
		t.Errorf("json fixture = %q %v, want hi [data:image/png;base64,xx]", text, images)
	}

	turns := messageTurns([]musatPromptMessage{
		{Role: "system", Content: "  s  "},
		{Role: "", Content: "u"},
		{Role: "assistant", Content: nil},
	})
	wantTurns := [][2]string{{"system", "s"}, {"user", "u"}}
	if !slices.Equal(turns, wantTurns) {
		t.Errorf("messageTurns = %v, want %v", turns, wantTurns)
	}
}

// TestMusatDOMScripts pins the upstream selectors inside every ported DOM
// script. The strings are data; a selector edit must fail here.
func TestMusatDOMScripts(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   []string
	}{
		{"PAGE_STATE", musatPageState, []string{"textarea", "data-hatch-shell-hydration-state", "Connecting...", "readyState"}},
		{"CHAT_STATE", musatChatState, []string{"hatch-agent-bubble-bg", "hatch-chat-attachment-presentation-", "Stop", "hatch-inline-approval-card", "overflowY", "agentCount"}},
		{"DENY_APPROVALS", musatDenyApprovals, []string{"hatch-inline-approval-card", "deny|decline|reject|don.t allow"}},
		{"LAST_BUBBLE_MEDIA", musatLastBubbleMedia, []string{"hatch-agent-bubble-bg", "video, source", "a[href]", "outerHTML"}},
		{"fillInputScript", musatFillInputTemplate, []string{"textarea", "HTMLTextAreaElement", "dispatchEvent(new Event('input'"}},
		{"CLICK_SEND", musatClickSend, []string{"send|发送", "aria-label", "data-testid", "offsetParent"}},
		{"INPUT_EMPTY", musatInputEmpty, []string{"textarea", ".value"}},
		{"attachFileScript", musatAttachFileTemplate, []string{`input[type=\"file\"]`, "DataTransfer", "new File", "atob"}},
		{"fetchAsBase64Script", musatFetchAsBase64Template, []string{"await fetch", "arrayBuffer", "btoa", "blob"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.want {
				if !strings.Contains(tc.script, want) {
					t.Errorf("%s missing %q", tc.name, want)
				}
			}
		})
	}

	if got := musatFillInputScript(`a"b`); !strings.Contains(got, `a\"b`) {
		t.Errorf("fill script did not JSON-quote the text: %s", got)
	}
	if got := musatAttachFileScript("AAA", "image/png", "x.png"); !strings.Contains(got, `"image/png"`) || !strings.Contains(got, `"x.png"`) {
		t.Errorf("attach script did not quote mime/filename: %s", got)
	}
	if got := musatFetchAsBase64Script("blob:https://muse.ai/x"); !strings.Contains(got, `"blob:https://muse.ai/x"`) {
		t.Errorf("fetch script did not quote the url: %s", got)
	}
}

// fakeMusatPage answers the turn loop's scripts with scripted snapshots. No
// Chrome, no network.
type fakeMusatPage struct {
	navigated  string
	chatStates []musatChatSnapshot
	chatIndex  int
	filled     string
	sends      int
	closed     bool
}

func (p *fakeMusatPage) Navigate(_ context.Context, url string) error {
	p.navigated = url
	return nil
}

func (p *fakeMusatPage) Evaluate(_ context.Context, script string) (any, error) {
	switch {
	case script == musatPageState:
		return map[string]any{"ready": true, "hasInput": true, "path": "/thread/new", "head": ""}, nil
	case script == musatChatState:
		if len(p.chatStates) == 0 {
			return nil, errors.New("no scripted chat state")
		}
		state := p.chatStates[len(p.chatStates)-1]
		if p.chatIndex < len(p.chatStates) {
			state = p.chatStates[p.chatIndex]
			p.chatIndex++
		}
		return state, nil
	case strings.Contains(script, "HTMLTextAreaElement"):
		p.filled = script
		return map[string]any{"ok": true, "len": 1}, nil
	case script == musatClickSend:
		p.sends++
		return "clicked", nil
	case script == musatInputEmpty:
		return true, nil
	case script == musatLastBubbleMedia:
		return map[string]any{"links": []string{}, "html": ""}, nil
	case strings.Contains(script, "await fetch"):
		return map[string]any{"ok": true, "mime": "image/png", "b64": "QUJD"}, nil
	default:
		return nil, fmt.Errorf("unexpected script: %s", script)
	}
}

func (p *fakeMusatPage) PressEnter(context.Context) error { return nil }

func (p *fakeMusatPage) Close() error {
	p.closed = true
	return nil
}

type fakeMusatRunner struct {
	key    string
	cookie string
	page   musatBrowserPage
}

func (r *fakeMusatRunner) Open(_ context.Context, key, cookieHeader string) (musatBrowserPage, error) {
	r.key, r.cookie = key, cookieHeader
	return r.page, nil
}

// TestMusatBrowserTurn drives the whole turn loop through the fake page: ready
// probe, base snapshot, fill, send, poll deltas, stable completion.
func TestMusatBrowserTurn(t *testing.T) {
	cookie := "hatch_sess=s"
	page := &fakeMusatPage{chatStates: []musatChatSnapshot{
		{AgentCount: 0},
		{AgentCount: 1, LastText: "Hello", Generating: true},
		{AgentCount: 1, LastText: "Hello world", Generating: true},
		{AgentCount: 1, LastText: "Hello world"},
		{AgentCount: 1, LastText: "Hello world"},
		{AgentCount: 1, LastText: "Hello world"},
		{AgentCount: 1, LastText: "Hello world"},
	}}
	runner := &fakeMusatRunner{page: page}
	var deltas []string
	res, err := musatBrowserTurn(context.Background(), sha256Hex(cookie), cookie,
		[]musatPromptMessage{{Role: "user", Content: "hi"}}, "", func(d string) { deltas = append(deltas, d) }, runner)
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if res.Text != "Hello world" {
		t.Errorf("text = %q, want Hello world", res.Text)
	}
	if !slices.Equal(deltas, []string{"Hello", " world"}) {
		t.Errorf("deltas = %v, want [Hello  world]", deltas)
	}
	if runner.key != sha256Hex(cookie) || runner.cookie != cookie {
		t.Errorf("runner key/cookie = %q/%q", runner.key, runner.cookie)
	}
	if page.navigated != musatNewThreadURL {
		t.Errorf("navigated = %q, want %q", page.navigated, musatNewThreadURL)
	}
	if page.sends != 1 || !strings.Contains(page.filled, `"hi"`) {
		t.Errorf("sends = %d, filled = %q", page.sends, page.filled)
	}
	if !page.closed {
		t.Error("page not closed")
	}
}

// TestMusatBrowserTurnMedia pins the media branch: an attachment appearing in
// the chat state is downloaded in-page as base64.
func TestMusatBrowserTurnMedia(t *testing.T) {
	page := &fakeMusatPage{chatStates: []musatChatSnapshot{
		{AgentCount: 0},
		{AgentCount: 1, LastText: "Here is your image",
			Attachments: []musatAttachment{{TID: "hatch-chat-attachment-presentation-image", Kind: "image", Src: "blob:x", W: 10, H: 20}}},
	}}
	runner := &fakeMusatRunner{page: page}
	res, err := musatBrowserTurn(context.Background(), "key", "hatch_sess=s",
		[]musatPromptMessage{{Role: "user", Content: "draw"}}, "image", nil, runner)
	if err != nil {
		t.Fatalf("media turn: %v", err)
	}
	if res.Media == nil || res.Media.B64 != "QUJD" || res.Media.Mime != "image/png" || res.Media.Width != 10 || res.Media.Height != 20 {
		t.Errorf("media = %+v, want QUJD image/png 10x20", res.Media)
	}
}

// TestMusatSeedCookieParams pins how seeded muse.ai cookies are scoped: the
// __Host- prefix forbids a Domain attribute, so those must be host-only (origin
// URL, no Domain) or Chrome drops them, while ordinary cookies stay
// subdomain-wide. A jar keeps the host-only one off subdomains.
func TestMusatSeedCookieParams(t *testing.T) {
	host := musatCookieParams("__Host-hatch_sess", "s")
	if host.Domain != "" || host.URL != musatSite {
		t.Errorf("__Host- cookie domain/url = %q/%q, want no domain and url %q", host.Domain, host.URL, musatSite)
	}
	if host.Path != "/" || host.Secure == nil || !*host.Secure {
		t.Errorf("__Host- cookie must keep Path=/ and Secure: %+v", host)
	}
	plain := musatCookieParams("hatch_sess", "s")
	if plain.Domain != ".muse.ai" || plain.URL != "" {
		t.Errorf("plain cookie domain/url = %q/%q, want .muse.ai and no url", plain.Domain, plain.URL)
	}

	site, err := url.Parse(musatSite)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(site, []*http.Cookie{
		{Name: host.Name, Value: host.Value, Domain: host.Domain, Path: host.Path, Secure: true},
		{Name: plain.Name, Value: plain.Value, Domain: plain.Domain, Path: plain.Path, Secure: true},
	})
	names := func(u *url.URL) []string {
		var got []string
		for _, c := range jar.Cookies(u) {
			got = append(got, c.Name)
		}
		slices.Sort(got)
		return got
	}
	if got := names(site); !slices.Equal(got, []string{"__Host-hatch_sess", "hatch_sess"}) {
		t.Errorf("cookies for muse.ai = %v, want both", got)
	}
	sub := *site
	sub.Host = "api." + site.Host
	if got := names(&sub); !slices.Equal(got, []string{"hatch_sess"}) {
		t.Errorf("cookies for subdomain = %v, want only hatch_sess", got)
	}
}

func TestMusatOpenUsesFetchedBrowser(t *testing.T) {
	resolve, allocate := musatResolveBrowser, musatNewAllocator
	t.Cleanup(func() { musatResolveBrowser, musatNewAllocator = resolve, allocate })
	path := filepath.Join(t.TempDir(), "chrome.exe")
	musatResolveBrowser = func(context.Context) (string, error) { return path, nil }
	var commands [][]string
	musatNewAllocator = func(ctx context.Context, opts ...chromedp.ExecAllocatorOption) (context.Context, context.CancelFunc) {
		// Inspect the actual command assembled by chromedp, then stop before exec.
		opts = append(opts, chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
			commands = append(commands, cmd.Args)
			cmd.Err = errors.New("offline fixture")
		}))
		return chromedp.NewExecAllocator(ctx, opts...)
	}
	r := newMusatCDPRunner(time.Minute)
	for _, account := range []string{"first", "second"} {
		_, err := r.Open(t.Context(), account, "")
		if musatStatusForError(err) != http.StatusBadGateway || len(commands) == 0 {
			t.Fatalf("expected synthetic launch failure after resolution, got %v", err)
		}
		args := commands[len(commands)-1]
		if args[0] != path {
			t.Fatalf("exec path = %q, want %q", args[0], path)
		}
		for _, flag := range []string{"--headless", "--no-sandbox", "--disable-dev-shm-usage"} {
			if !slices.Contains(args, flag) {
				t.Errorf("missing %s in %v", flag, args)
			}
		}
	}
	musatResolveBrowser = func(context.Context) (string, error) {
		return "", errors.New("automatic download disabled by BROWSER_AUTO_DOWNLOAD=false")
	}
	_, err := r.Open(t.Context(), "third", "")
	if musatStatusForError(err) != http.StatusServiceUnavailable || musatCodeForError(err) != "muse_web_browser_unavailable" || len(commands) != 2 {
		t.Fatalf("unavailable error = %v, launch attempts = %d", err, len(commands))
	}
	for _, hint := range []string{"CHROME_PATH", "PATH", "browser-runtime", "Chrome for Testing", "BROWSER_AUTO_DOWNLOAD=false"} {
		if !strings.Contains(err.Error(), hint) {
			t.Errorf("missing %q in %v", hint, err)
		}
	}
}

// TestMusatCDPRunnerSweepsIdleContexts pins the reduced-footprint rule: an
// idle context past the TTL is closed, an in-use one survives.
func TestMusatCDPRunnerSweepsIdleContexts(t *testing.T) {
	r := newMusatCDPRunner(time.Minute)
	now := time.Unix(1_000, 0)
	closedIdle, closedLive := false, false
	r.entries["idle"] = &musatCDPEntry{lastUsed: now.Add(-2 * time.Minute), cancel: func() { closedIdle = true }}
	r.entries["live"] = &musatCDPEntry{refs: 1, lastUsed: now.Add(-2 * time.Minute), cancel: func() { closedLive = true }}
	r.sweepLocked(now)
	if !closedIdle {
		t.Error("idle context was not closed")
	}
	if closedLive {
		t.Error("in-use context was closed")
	}
	if _, ok := r.entries["idle"]; ok {
		t.Error("idle entry not removed")
	}
	if _, ok := r.entries["live"]; !ok {
		t.Error("live entry removed")
	}
}

func TestMusatProvisioningGates(t *testing.T) {
	oldResolve := musatResolveBrowser
	global, enabled := webExecutorsGloballyEnabled.Load(), musatWebEnabled.Load()
	t.Cleanup(func() {
		musatResolveBrowser = oldResolve
		SetWebExecutorsEnabled(global)
		SetMusatWebEnabled(enabled)
	})
	SetWebExecutorsEnabled(false)
	for _, tt := range []struct {
		name, master, provider string
		toggle                 bool
		status, calls          int
	}{
		{"defaults", "", "", false, 403, 0},
		{"provider only", "", "true", false, 403, 0},
		{"global only", "true", "", false, 403, 0},
		{"kill switch", "true", "false", true, 403, 0},
		{"both enabled", "true", "true", false, 503, 1},
		{"dashboard enabled", "true", "", true, 503, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ENABLE_WEB_EXECUTORS", tt.master)
			t.Setenv("MUSE_WEB_ENABLED", tt.provider)
			SetMusatWebEnabled(tt.toggle)
			calls := 0
			musatResolveBrowser = func(context.Context) (string, error) {
				calls++
				return "", errors.New("offline resolver")
			}
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) *http.Response {
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}
			})}
			rec := httptest.NewRecorder()
			err := ForwardMusatWeb(rec, &Request{Ctx: t.Context(), Client: client, APIKey: "fixture", ConnectionID: t.Name(),
				Body: []byte(`{"messages":[{"role":"user","content":"hi"}]}`)})
			if err == nil || rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("status %d, resolver calls %d, error %v", rec.Code, calls, err)
			}
			if calls == 1 && !strings.Contains(rec.Body.String(), "muse_web_browser_unavailable") {
				t.Errorf("unexpected error response %s", rec.Body)
			}
		})
	}
}

// TestForwardMusatWebGatesOff pins that both gates still answer 403 before any
// browser work when they are OFF.
func TestForwardMusatWebGatesOff(t *testing.T) {
	prevGlobal, prevMusat := WebExecutorsEnabled(), MusatWebEnabled()
	t.Setenv("ENABLE_WEB_EXECUTORS", "false")
	t.Setenv("MUSE_WEB_ENABLED", "false")
	SetWebExecutorsEnabled(false)
	SetMusatWebEnabled(false)
	t.Cleanup(func() {
		SetWebExecutorsEnabled(prevGlobal)
		SetMusatWebEnabled(prevMusat)
	})

	rec := httptest.NewRecorder()
	err := ForwardMusatWeb(rec, &Request{Ctx: context.Background()})
	if err == nil {
		t.Fatal("want an error when the gates are off")
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// TestForwardMusatWebGlobalGateOff pins the master gate's error code before
// any browser work: ENABLE_WEB_EXECUTORS off means web_executors_disabled,
// even when the per-provider switch is on.
func TestForwardMusatWebGlobalGateOff(t *testing.T) {
	prevGlobal, prevMusat := WebExecutorsEnabled(), MusatWebEnabled()
	t.Setenv("ENABLE_WEB_EXECUTORS", "false")
	t.Setenv("MUSE_WEB_ENABLED", "true")
	SetWebExecutorsEnabled(false)
	SetMusatWebEnabled(true)
	t.Cleanup(func() {
		SetWebExecutorsEnabled(prevGlobal)
		SetMusatWebEnabled(prevMusat)
	})
	rec := httptest.NewRecorder()
	if err := ForwardMusatWeb(rec, &Request{Ctx: context.Background()}); err == nil {
		t.Fatal("want an error when the global gate is off")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "web_executors_disabled") {
		t.Errorf("body = %q, want web_executors_disabled", rec.Body.String())
	}
}

// TestMusatWebKillSwitchOverridesToggle pins MUSE_WEB_ENABLED=false as the
// operator kill-switch: it wins over a dashboard toggle that is ON. The
// mutation check restores the env and proves the toggle takes over again.
func TestMusatWebKillSwitchOverridesToggle(t *testing.T) {
	prevGlobal, prevMusat := WebExecutorsEnabled(), MusatWebEnabled()
	t.Setenv("ENABLE_WEB_EXECUTORS", "true")
	t.Setenv("MUSE_WEB_ENABLED", "false")
	SetWebExecutorsEnabled(false)
	SetMusatWebEnabled(true)
	t.Cleanup(func() {
		SetWebExecutorsEnabled(prevGlobal)
		SetMusatWebEnabled(prevMusat)
	})
	if MusatWebEnabled() {
		t.Fatal("MUSE_WEB_ENABLED=false must override the toggle")
	}
	rec := httptest.NewRecorder()
	if err := ForwardMusatWeb(rec, &Request{Ctx: context.Background()}); err == nil {
		t.Fatal("want an error when the kill-switch is set")
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "muse_web_disabled") {
		t.Fatalf("status/body = %d %q, want 403 muse_web_disabled", rec.Code, rec.Body.String())
	}
	// Mutation check: without the env override the toggle is authoritative.
	t.Setenv("MUSE_WEB_ENABLED", "")
	if !MusatWebEnabled() {
		t.Fatal("toggle ON must be honoured once the kill-switch is cleared")
	}
}
