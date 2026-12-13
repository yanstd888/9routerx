// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
// Ported from github.com/decolua/9router open-sse (MIT), muse-web executor (1742745).
package executor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"9routerx/proxy/internal/browserlogin"
	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/log"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/webexec"
)

// muse.ai turn-loop constants, ported verbatim from muse-web.js.
const (
	musatNewThreadURL = musatSite + "/thread/new"

	musatPageReadyTimeout  = 45 * time.Second
	musatReadyPoll         = 250 * time.Millisecond
	musatPollInterval      = 300 * time.Millisecond
	musatStablePollsDone   = 4
	musatStablePollsForce  = 12
	musatStallAfter        = 15 * time.Second
	musatFirstTokenTimeout = 45 * time.Second
	musatChatTimeout       = 300 * time.Second

	musatMediaPoll         = 600 * time.Millisecond
	musatMediaOverrun      = 2.5
	musatImageTimeout      = 240 * time.Second
	musatVideoTimeout      = 600 * time.Second
	musatMaxChatImages     = 8
	musatEvalTimeout       = 30 * time.Second
	musatClickSendTimeout  = 5 * time.Second
	musatClickSendInterval = 100 * time.Millisecond
)

// musatMediaGrace is MEDIA_GRACE: muse.ai posts a completion sentence a few
// seconds before the attachment blob is ready, so a text-only reply may still
// be finalising.
var musatMediaGrace = map[string]time.Duration{
	"video": 90 * time.Second,
	"image": 8 * time.Second,
}

// musatWebRate is the per-connection sliding window, the claude-web pattern.
var musatWebRate = webexec.NewRateLimiter(20, time.Minute)

// musatWebPool tracks the browser session slots and the per-account rate
// window. Its idle TTL also bounds the cached browser contexts below.
var musatWebPool = webexec.NewPool()

// musatCDPBrowser is the process-wide CDP runner. One browser context per
// account, keyed by the sha256 of the original cookie header.
var musatCDPBrowser musatBrowserRunner = newMusatCDPRunner(webexec.DefaultIdleTTL)

// ─── Errors ─────────────────────────────────────────────────────────────────

type musatErrorKind int

const (
	musatErrUpstream musatErrorKind = iota
	musatErrAuth
	musatErrQuota
	musatErrTimeout
	musatErrAborted
	musatErrUnavailable
)

type musatWebError struct {
	kind musatErrorKind
	msg  string
}

func (e *musatWebError) Error() string { return e.msg }

func musatErrorf(kind musatErrorKind, format string, args ...any) error {
	return &musatWebError{kind: kind, msg: fmt.Sprintf(format, args...)}
}

func musatStatusForError(err error) int {
	var me *musatWebError
	if !errors.As(err, &me) {
		if errors.Is(err, context.Canceled) {
			return 499
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return http.StatusGatewayTimeout
		}
		return http.StatusInternalServerError
	}
	switch me.kind {
	case musatErrAuth:
		return http.StatusUnauthorized
	case musatErrQuota:
		return http.StatusTooManyRequests
	case musatErrTimeout:
		return http.StatusGatewayTimeout
	case musatErrAborted:
		return 499
	case musatErrUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func musatCodeForError(err error) string {
	var me *musatWebError
	if !errors.As(err, &me) {
		return "muse_web_error"
	}
	switch me.kind {
	case musatErrAuth:
		return "muse_web_auth"
	case musatErrQuota:
		return "muse_web_quota"
	case musatErrTimeout:
		return "muse_web_timeout"
	case musatErrAborted:
		return "muse_web_aborted"
	case musatErrUnavailable:
		return "muse_web_browser_unavailable"
	default:
		return "muse_web_upstream"
	}
}

// ─── DOM snapshots ──────────────────────────────────────────────────────────

type musatPageSnapshot struct {
	Ready    bool   `json:"ready"`
	HasInput bool   `json:"hasInput"`
	Path     string `json:"path"`
	Head     string `json:"head"`
}

type musatAttachment struct {
	TID  string `json:"tid"`
	Kind string `json:"kind"`
	Src  string `json:"src"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

type musatChatSnapshot struct {
	AgentCount  int               `json:"agentCount"`
	LastText    string            `json:"lastText"`
	Generating  bool              `json:"generating"`
	Approval    bool              `json:"approval"`
	Attachments []musatAttachment `json:"attachments"`
	Tail        string            `json:"tail"`
}

type musatMediaProbe struct {
	Links []string `json:"links"`
	HTML  string   `json:"html"`
}

type musatMedia struct {
	B64    string
	Mime   string
	Width  int
	Height int
}

type musatTurnResult struct {
	Text  string
	Media *musatMedia
}

// musatDecode re-decodes a by-value CDP result through JSON, the same shape the
// upstream page objects have.
func musatDecode[T any](raw any) (T, error) {
	var out T
	b, err := json.Marshal(raw)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	return out, nil
}

// ─── Browser interfaces ────────────────────────────────────────────────────

// musatBrowserPage is the small slice of a CDP page the turn loop needs. The
// fake in tests implements it, so the whole loop runs with no Chrome and no
// network.
type musatBrowserPage interface {
	Navigate(ctx context.Context, url string) error
	Evaluate(ctx context.Context, script string) (any, error)
	PressEnter(ctx context.Context) error
	Close() error
}

// musatBrowserRunner opens (or reuses) one account's browser context and
// returns a page in it.
type musatBrowserRunner interface {
	Open(ctx context.Context, key, cookieHeader string) (musatBrowserPage, error)
}

// ─── CDP runner ────────────────────────────────────────────────────────────

type musatCDPEntry struct {
	once     sync.Once
	browser  context.Context
	cancel   context.CancelFunc
	startErr error
	refs     int
	lastUsed time.Time
}

// musatCDPRunner caches one browser per account key. The context is closed
// when no page has used it for the pool TTL; the sweep runs on Open and Close,
// so idle accounts cost nothing and no background poll is started.
type musatCDPRunner struct {
	mu      sync.Mutex
	entries map[string]*musatCDPEntry
	ttl     time.Duration
	now     func() time.Time
}

func newMusatCDPRunner(ttl time.Duration) *musatCDPRunner {
	return &musatCDPRunner{
		entries: map[string]*musatCDPEntry{},
		ttl:     ttl,
		now:     time.Now,
	}
}

func (r *musatCDPRunner) Open(ctx context.Context, key, cookieHeader string) (musatBrowserPage, error) {
	executable := browserlogin.FindBrowser()
	if executable == "" {
		return nil, musatErrorf(musatErrUnavailable,
			"Muse Web needs a Chrome/Chromium binary; install Google Chrome or set CHROME_PATH to an existing Chrome")
	}

	now := r.now()
	r.mu.Lock()
	r.sweepLocked(now)
	entry := r.entries[key]
	if entry == nil {
		entry = &musatCDPEntry{}
		r.entries[key] = entry
	}
	entry.refs++
	entry.lastUsed = now
	r.mu.Unlock()

	entry.once.Do(func() {
		allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
			chromedp.ExecPath(executable),
			chromedp.Headless,
			chromedp.NoSandbox,
			chromedp.UserAgent(musatUserAgent),
		)
		browserCtx, cancelTab := chromedp.NewContext(allocCtx)
		entry.cancel = func() {
			cancelTab()
			cancelAlloc()
		}
		// Start the browser on the long-lived context before any request tab
		// is made: a child of a context without a browser would start its own.
		if err := chromedp.Do(browserCtx); err != nil {
			entry.startErr = err
			return
		}
		entry.browser = browserCtx
	})
	if entry.startErr != nil {
		r.release(key)
		r.mu.Lock()
		if current := r.entries[key]; current != nil && current.refs == 0 {
			if current.cancel != nil {
				current.cancel()
			}
			delete(r.entries, key)
		}
		r.mu.Unlock()
		return nil, musatErrorf(musatErrUpstream, "start muse.ai browser: %v", entry.startErr)
	}

	pageCtx, cancelPage := chromedp.NewContext(entry.browser)
	page := &musatCDPPage{ctx: pageCtx, cancel: cancelPage, runner: r, key: key}
	if err := page.seedCookies(cookieHeader); err != nil {
		_ = page.Close()
		return nil, err
	}
	return page, nil
}

func (r *musatCDPRunner) release(key string) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[key]
	if entry == nil {
		return
	}
	if entry.refs > 0 {
		entry.refs--
	}
	entry.lastUsed = now
	r.sweepLocked(now)
}

// sweepLocked closes contexts idle past the TTL. Callers hold mu.
func (r *musatCDPRunner) sweepLocked(now time.Time) {
	for key, entry := range r.entries {
		if entry.refs != 0 || now.Sub(entry.lastUsed) <= r.ttl {
			continue
		}
		if entry.cancel != nil {
			entry.cancel()
		}
		delete(r.entries, key)
	}
}

type musatCDPPage struct {
	ctx    context.Context
	cancel context.CancelFunc
	runner *musatCDPRunner
	key    string
}

func (p *musatCDPPage) Navigate(ctx context.Context, url string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opCtx, cancel := context.WithTimeout(p.ctx, musatPageReadyTimeout)
	defer cancel()
	return chromedp.Do(opCtx, chromedp.Navigate(url))
}

func (p *musatCDPPage) Evaluate(ctx context.Context, script string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opCtx, cancel := context.WithTimeout(p.ctx, musatEvalTimeout)
	defer cancel()
	return chromedp.Run(opCtx, chromedp.Evaluate[any](script, chromedp.EvalAwaitPromise))
}

func (p *musatCDPPage) PressEnter(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opCtx, cancel := context.WithTimeout(p.ctx, musatEvalTimeout)
	defer cancel()
	return chromedp.Do(opCtx, chromedp.KeyEvent("\r"))
}

func (p *musatCDPPage) Close() error {
	p.cancel()
	p.runner.release(p.key)
	return nil
}

// seedCookies puts the rotated /api/session header into the browser jar. It
// runs on every request because muse.ai rotates the cookies continuously.
func (p *musatCDPPage) seedCookies(cookieHeader string) error {
	for _, pair := range musatCookiePairs(cookieHeader) {
		domain := ".muse.ai"
		if strings.HasPrefix(pair[0], "__Host-") {
			// A dotted Domain makes Chrome reject a __Host- cookie.
			domain = "muse.ai"
		}
		secure, httpOnly := true, false
		if _, err := chromedp.Call(p.ctx, network.SetCookie, network.SetCookieParams{
			Name:     pair[0],
			Value:    pair[1],
			Domain:   domain,
			Path:     "/",
			Secure:   &secure,
			HTTPOnly: &httpOnly,
			SameSite: network.CookieSameSiteLax,
		}); err != nil {
			return musatErrorf(musatErrUpstream, "seed muse.ai cookies: %v", err)
		}
	}
	return nil
}

// musatCookiePairs splits a Cookie header into name/value pairs, skipping
// attributes and empty values (upstream parseCookiePairs, narrowed to what the
// jar needs).
func musatCookiePairs(header string) [][2]string {
	attrs := map[string]bool{
		"path": true, "domain": true, "expires": true, "max-age": true,
		"secure": true, "httponly": true, "samesite": true,
	}
	var pairs [][2]string
	for _, part := range strings.Split(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if name == "" || value == "" || attrs[strings.ToLower(name)] {
			continue
		}
		pairs = append(pairs, [2]string{name, value})
	}
	return pairs
}

// ─── Turn loop ────────────────────────────────────────────────────────────

// musatBrowserTurn is the browser half of the upstream executor: open the
// account context, wait for /thread/new, fill and send the prompt, then poll
// the reply (or wait for the generated media attachment).
func musatBrowserTurn(ctx context.Context, accountKey, cookieHeader string, messages []musatPromptMessage, mediaKind string, onDelta func(string), runner musatBrowserRunner) (musatTurnResult, error) {
	var result musatTurnResult
	prompt, images := flattenMessages(messages)
	if prompt == "" {
		return result, musatErrorf(musatErrUpstream, "No user message found")
	}

	page, err := runner.Open(ctx, accountKey, cookieHeader)
	if err != nil {
		return result, err
	}
	defer func() { _ = page.Close() }()

	if err := page.Navigate(ctx, musatNewThreadURL); err != nil {
		return result, musatErrorf(musatErrUpstream, "navigate muse.ai thread: %v", err)
	}
	if _, err := musatWaitForThreadReady(ctx, page); err != nil {
		return result, err
	}
	base, err := musatReadChatState(ctx, page)
	if err != nil {
		return result, err
	}
	if _, err := musatAttachImages(ctx, page, images); err != nil {
		return result, err
	}
	if err := musatSendPrompt(ctx, page, prompt); err != nil {
		return result, err
	}

	if mediaKind != "" {
		att, err := musatWaitForMedia(ctx, page, base, mediaKind, musatMediaTimeout(mediaKind))
		if err != nil {
			return result, err
		}
		media, err := musatDownloadMedia(ctx, page, att, mediaKind)
		if err != nil {
			return result, err
		}
		result.Media = &media
		return result, nil
	}

	result.Text, err = musatPollChat(ctx, page, base, onDelta)
	return result, err
}

func musatMediaTimeout(kind string) time.Duration {
	if kind == "video" {
		return musatVideoTimeout
	}
	return musatImageTimeout
}

func musatWaitForThreadReady(ctx context.Context, page musatBrowserPage) (musatPageSnapshot, error) {
	deadline := time.Now().Add(musatPageReadyTimeout)
	var state musatPageSnapshot
	for time.Now().Before(deadline) {
		if err := musatSleep(ctx, musatReadyPoll); err != nil {
			return state, musatErrorf(musatErrAborted, "request aborted")
		}
		raw, err := page.Evaluate(ctx, musatPageState)
		if err != nil {
			// Page navigating; poll again.
			continue
		}
		decoded, err := musatDecode[musatPageSnapshot](raw)
		if err != nil {
			continue
		}
		state = decoded
		if state.Ready {
			return state, nil
		}
	}
	head := strings.ToLower(state.Head)
	for _, hint := range musatLoginHints {
		if strings.Contains(head, hint) {
			return state, musatErrorf(musatErrAuth, "muse.ai redirected to login; cookies are no longer valid")
		}
	}
	return state, musatErrorf(musatErrTimeout, "muse.ai page did not become ready")
}

func musatReadChatState(ctx context.Context, page musatBrowserPage) (musatChatSnapshot, error) {
	var state musatChatSnapshot
	raw, err := page.Evaluate(ctx, musatChatState)
	if err != nil {
		return state, musatErrorf(musatErrUpstream, "read muse.ai chat state: %v", err)
	}
	state, err = musatDecode[musatChatSnapshot](raw)
	if err != nil {
		return state, musatErrorf(musatErrUpstream, "decode muse.ai chat state: %v", err)
	}
	tail, low := state.Tail, strings.ToLower(state.Tail)
	for _, hint := range musatQuotaHints {
		i := strings.Index(low, strings.ToLower(hint))
		if i < 0 {
			continue
		}
		// Only a finished agent reply that says so counts; the page tail also
		// holds the prompt and the sidebar.
		if !state.Generating && strings.Contains(strings.ToLower(state.LastText), strings.ToLower(hint)) {
			start, end := i-120, i+120
			if start < 0 {
				start = 0
			}
			if end > len(tail) {
				end = len(tail)
			}
			snippet := strings.Join(strings.Fields(tail[start:end]), " ")
			return state, musatErrorf(musatErrQuota, "muse.ai reports the account is out of quota: …%s…", snippet)
		}
	}
	return state, nil
}

func musatDenyPendingApprovals(ctx context.Context, page musatBrowserPage) {
	_, _ = page.Evaluate(ctx, musatDenyApprovals)
}

func musatSendPrompt(ctx context.Context, page musatBrowserPage, prompt string) error {
	raw, err := page.Evaluate(ctx, musatFillInputScript(prompt))
	if err != nil {
		return musatErrorf(musatErrUpstream, "fill muse.ai chat input: %v", err)
	}
	var filled struct {
		OK  bool   `json:"ok"`
		Err string `json:"err"`
	}
	if err := musatDecodeInto(raw, &filled); err != nil {
		return musatErrorf(musatErrUpstream, "decode muse.ai fill result: %v", err)
	}
	if !filled.OK {
		return musatErrorf(musatErrUpstream, "cannot fill muse.ai chat input: %s", filled.Err)
	}

	deadline := time.Now().Add(musatClickSendTimeout)
	for time.Now().Before(deadline) {
		raw, err := page.Evaluate(ctx, musatClickSend)
		if err != nil {
			return musatErrorf(musatErrUpstream, "click muse.ai send: %v", err)
		}
		var outcome string
		if derr := musatDecodeInto(raw, &outcome); derr == nil && outcome == "clicked" {
			return nil
		}
		if err := musatSleep(ctx, musatClickSendInterval); err != nil {
			return musatErrorf(musatErrAborted, "request aborted")
		}
	}

	if err := page.PressEnter(ctx); err != nil {
		return musatErrorf(musatErrUpstream, "press Enter in muse.ai chat: %v", err)
	}
	if err := musatSleep(ctx, 500*time.Millisecond); err != nil {
		return musatErrorf(musatErrAborted, "request aborted")
	}
	raw, err = page.Evaluate(ctx, musatInputEmpty)
	if err != nil {
		return musatErrorf(musatErrUpstream, "read muse.ai input state: %v", err)
	}
	var empty bool
	if err := musatDecodeInto(raw, &empty); err != nil {
		return musatErrorf(musatErrUpstream, "decode muse.ai input state: %v", err)
	}
	if !empty {
		return musatErrorf(musatErrUpstream, "send button not found and Enter did not submit")
	}
	return nil
}

// musatPollChat polls the agent bubble and emits text deltas until the reply is
// stable. Completion is text-stability based because the stop button sticks.
func musatPollChat(ctx context.Context, page musatBrowserPage, base musatChatSnapshot, onDelta func(string)) (string, error) {
	baseCount := base.AgentCount
	baseText := base.LastText
	started := time.Now()
	emitted, last := "", ""
	stable := 0
	gotFirst := false

	for {
		if err := ctx.Err(); err != nil {
			return "", musatErrorf(musatErrAborted, "request aborted")
		}
		elapsed := time.Since(started)
		if elapsed > musatChatTimeout {
			return "", musatErrorf(musatErrTimeout, "assistant reply timed out")
		}
		if !gotFirst && elapsed > musatFirstTokenTimeout {
			return "", musatErrorf(musatErrTimeout, "no first token from assistant")
		}
		if err := musatSleep(ctx, musatPollInterval); err != nil {
			return "", musatErrorf(musatErrAborted, "request aborted")
		}

		state, err := musatReadChatState(ctx, page)
		if err != nil {
			return "", err
		}
		if state.Approval {
			musatDenyPendingApprovals(ctx, page)
			continue
		}
		text := state.LastText
		isNew := state.AgentCount > baseCount || (text != "" && text != baseText)
		if !isNew || text == "" {
			if elapsed > musatStallAfter && musatContainsAny(state.Tail, musatStallHints) {
				return "", musatErrorf(musatErrTimeout, "upstream workspace is stuck connecting")
			}
			continue
		}
		gotFirst = true
		if text != last {
			delta := text
			if strings.HasPrefix(text, emitted) {
				delta = text[len(emitted):]
			}
			if delta != "" {
				emitted = text
				if onDelta != nil {
					onDelta(delta)
				}
			}
			last = text
			stable = 0
			continue
		}
		stable++
		if (!state.Generating && stable >= musatStablePollsDone) || stable >= musatStablePollsForce {
			return emitted, nil
		}
	}
}

func musatWaitForMedia(ctx context.Context, page musatBrowserPage, base musatChatSnapshot, kind string, timeout time.Duration) (musatAttachment, error) {
	var none musatAttachment
	baseAtts := len(base.Attachments)
	baseCount := base.AgentCount
	grace := musatMediaGrace[kind]
	if grace == 0 {
		grace = 8 * time.Second
	}
	started := time.Now()
	var textDoneAt time.Time
	denied, asked, busy := false, false, false
	var elapsed time.Duration

	for {
		elapsed = time.Since(started)
		if elapsed >= timeout && !(busy && elapsed < time.Duration(float64(timeout)*musatMediaOverrun)) {
			break
		}
		if err := musatSleep(ctx, musatMediaPoll); err != nil {
			return none, musatErrorf(musatErrAborted, "request aborted")
		}

		state, err := musatReadChatState(ctx, page)
		if err != nil {
			return none, err
		}
		if state.Approval {
			musatDenyPendingApprovals(ctx, page)
			denied = true
			textDoneAt = time.Time{}
			continue
		}
		var newAtts []musatAttachment
		if baseAtts < len(state.Attachments) {
			newAtts = state.Attachments[baseAtts:]
		}
		for _, att := range newAtts {
			if att.Src != "" && att.Kind == kind {
				return att, nil
			}
		}

		busy = state.Generating
		pendingAttachment := false
		for _, att := range newAtts {
			if strings.Contains(att.TID, kind) {
				busy = true
				pendingAttachment = true
			}
		}
		// An attachment node for this kind is present but its blob src has not
		// loaded yet: media is still finalising.
		if pendingAttachment {
			textDoneAt = time.Time{}
			continue
		}

		text := state.LastText
		if state.AgentCount > baseCount && text != "" && !state.Generating {
			if textDoneAt.IsZero() {
				textDoneAt = time.Now()
			} else if time.Since(textDoneAt) >= grace {
				if !asked {
					reason := ", as a single attachment."
					if denied {
						reason = " instead of uploading it."
					}
					log.Info("musat-web", fmt.Sprintf("%s not attached; asking for it in chat", kind))
					if err := musatSendPrompt(ctx, page, "Please attach the final "+kind+" file here in the chat"+reason); err != nil {
						return none, err
					}
					asked = true
					textDoneAt = time.Time{}
					baseCount = state.AgentCount
					continue
				}
				probe := musatMediaProbe{}
				if raw, err := page.Evaluate(ctx, musatLastBubbleMedia); err == nil {
					_ = musatDecodeInto(raw, &probe)
				}
				if url := musatPickMediaURL(probe.Links, kind); url != "" {
					log.Info("musat-web", fmt.Sprintf("%s delivered as link in text bubble", kind))
					return musatAttachment{Src: url, Kind: kind}, nil
				}
				if len(text) > 200 {
					text = text[:200]
				}
				return none, musatErrorf(musatErrUpstream, "muse.ai replied with text only: %s", text)
			}
		} else {
			textDoneAt = time.Time{}
		}
	}
	if busy {
		log.Warn("musat-web", fmt.Sprintf("%s still generating after %ds; giving up", kind, int(elapsed.Seconds())))
	}
	return none, musatErrorf(musatErrTimeout, "%s generation timed out", kind)
}

func musatDownloadMedia(ctx context.Context, page musatBrowserPage, att musatAttachment, kind string) (musatMedia, error) {
	var media musatMedia
	raw, err := page.Evaluate(ctx, musatFetchAsBase64Script(att.Src))
	if err != nil {
		return media, musatErrorf(musatErrUpstream, "download generated %s: %v", kind, err)
	}
	var res struct {
		OK   bool   `json:"ok"`
		Mime string `json:"mime"`
		B64  string `json:"b64"`
		Err  string `json:"err"`
	}
	if err := musatDecodeInto(raw, &res); err != nil {
		return media, musatErrorf(musatErrUpstream, "decode generated %s: %v", kind, err)
	}
	if !res.OK {
		return media, musatErrorf(musatErrUpstream, "failed to download generated %s: %s", kind, res.Err)
	}
	mime := res.Mime
	if mime == "" {
		if kind == "video" {
			mime = "video/mp4"
		} else {
			mime = "image/png"
		}
	}
	return musatMedia{B64: res.B64, Mime: mime, Width: att.W, Height: att.H}, nil
}

// musatPickMediaURL is upstream pickMediaUrl: the best media URL from a reply
// bubble, or "" when nothing looks like one.
func musatPickMediaURL(links []string, kind string) string {
	exts := []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif"}
	if kind == "video" {
		exts = []string{".mp4", ".webm", ".mov", ".m4v"}
	}
	hosts := []string{"videodelivery.net", "cloudflarestream.com", "cloudflarestorage.com",
		"amazonaws.com", "storage.googleapis.com", "blob.core.windows.net", "musecdn",
		"cdn.muse", "muse-cdn"}
	paths := []string{"/media/", "/download", "/dl/", "/video", "/attachment", "/files/"}
	score := func(u string) int {
		low := strings.ToLower(u)
		path := strings.SplitN(strings.SplitN(low, "?", 2)[0], "#", 2)[0]
		if strings.HasPrefix(u, "blob:") || musatHasSuffixAny(path, exts) {
			return 3
		}
		if musatContainsAny(low, hosts) {
			return 2
		}
		if musatContainsAny(low, paths) {
			return 1
		}
		return 0
	}
	var cands []string
	for _, u := range links {
		if u == "" || strings.HasPrefix(u, "mailto:") || strings.HasPrefix(u, "javascript:") {
			continue
		}
		cands = append(cands, u)
	}
	sort.SliceStable(cands, func(i, j int) bool { return score(cands[i]) > score(cands[j]) })
	if len(cands) > 0 && score(cands[0]) > 0 {
		return cands[0]
	}
	return ""
}

// ─── Input images ─────────────────────────────────────────────────────────

type musatResolvedImage struct {
	B64  string
	Mime string
}

var musatDataURLRe = regexp.MustCompile(`^data:(image/[^;]+);base64,(.+)$`)

func musatResolveImageRef(ctx context.Context, ref string) (*musatResolvedImage, error) {
	if m := musatDataURLRe.FindStringSubmatch(ref); m != nil {
		return &musatResolvedImage{B64: m[2], Mime: m[1]}, nil
	}
	if !strings.HasPrefix(strings.ToLower(ref), "http:") && !strings.HasPrefix(strings.ToLower(ref), "https:") {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", musatUserAgent)
	req.Header.Set("Accept", "image/*")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	mime := strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0])
	if mime == "" {
		mime = "image/png"
	}
	if !strings.HasPrefix(mime, "image/") {
		return nil, nil
	}
	return &musatResolvedImage{B64: base64.StdEncoding.EncodeToString(data), Mime: mime}, nil
}

func musatAttachImages(ctx context.Context, page musatBrowserPage, images []string) (int, error) {
	if len(images) == 0 {
		return 0, nil
	}
	attached, failed := 0, 0
	limit := len(images)
	if limit > musatMaxChatImages {
		limit = musatMaxChatImages
	}
	for idx, ref := range images[:limit] {
		img, err := musatResolveImageRef(ctx, ref)
		if err != nil || img == nil {
			failed++
			continue
		}
		ext := "png"
		if parts := strings.SplitN(img.Mime, "/", 2); len(parts) == 2 {
			ext = strings.Replace(parts[1], "jpeg", "jpg", 1)
			if ext == "" {
				ext = "png"
			}
		}
		raw, err := page.Evaluate(ctx, musatAttachFileScript(img.B64, img.Mime, fmt.Sprintf("input_%d.%s", idx, ext)))
		if err != nil {
			return attached, musatErrorf(musatErrUpstream, "attach image: %v", err)
		}
		var res struct {
			OK  bool   `json:"ok"`
			Err string `json:"err"`
		}
		if err := musatDecodeInto(raw, &res); err != nil {
			return attached, musatErrorf(musatErrUpstream, "decode attach result: %v", err)
		}
		if !res.OK {
			return attached, musatErrorf(musatErrUpstream, "failed to attach image: %s", res.Err)
		}
		attached++
	}
	if attached == 0 && failed > 0 {
		return 0, musatErrorf(musatErrUpstream, "could not download any input image (%d failed — check the URLs)", failed)
	}
	if attached > 0 {
		if err := musatSleep(ctx, time.Second); err != nil {
			return attached, musatErrorf(musatErrAborted, "request aborted")
		}
	}
	return attached, nil
}

// ─── Small helpers ────────────────────────────────────────────────────────

func musatDecodeInto(raw any, out any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func musatSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func musatContainsAny(haystack string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func musatHasSuffixAny(haystack string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(haystack, suffix) {
			return true
		}
	}
	return false
}

// ─── ForwardMusatWeb browser mode ────────────────────────────────────────

func musatMediaKind(model string) string {
	low := strings.ToLower(model)
	switch {
	case strings.Contains(low, "video"):
		return "video"
	case strings.Contains(low, "image"):
		return "image"
	default:
		return ""
	}
}

// forwardMusatBrowser runs the browser turn for a request whose gates have
// already passed. rawCookie is the operator's original header (the account
// key); liveCookie is the rotated header seeded into the jar.
func forwardMusatBrowser(w http.ResponseWriter, req *Request, ctx context.Context, client *http.Client, rawCookie, liveCookie, model string) error {
	accountKey := sha256Hex(rawCookie)
	connectionID := req.ConnectionID
	if connectionID == "" {
		connectionID = req.APIKey
	}
	if connectionID == "" {
		connectionID = accountKey
	}
	if !musatWebRate.Allow(connectionID, time.Now()) {
		handlerutil.WriteJSONErrorCode(w, http.StatusTooManyRequests, "muse_web_rate_limited",
			"musat-web rate limited: more than 20 requests per minute on one connection")
		return proxy.UpstreamFailure(http.StatusTooManyRequests, "musat-web rate limited")
	}

	slot, err := musatWebPool.Acquire("musat-web", accountKey)
	if err != nil {
		status := http.StatusServiceUnavailable
		code := "muse_web_pool_unavailable"
		if errors.Is(err, webexec.ErrRateLimited) {
			status, code = http.StatusTooManyRequests, "muse_web_rate_limited"
		}
		handlerutil.WriteJSONErrorCode(w, status, code, "musat-web: "+err.Error())
		return proxy.UpstreamFailure(status, "musat-web: "+err.Error())
	}
	defer musatWebPool.Release(slot)

	// Wake is best effort, exactly as upstream: a failed wake only leaves the
	// first request slower.
	if err := wakeMusatVM(ctx, client, liveCookie); err != nil {
		log.Warn("musat-web", "vm wake did not confirm", "error", err)
	}

	var parsed struct {
		Model     string               `json:"model"`
		Messages  []musatPromptMessage `json:"messages"`
		Stream    bool                 `json:"stream"`
		Tools     any                  `json:"tools"`
		Functions any                  `json:"functions"`
	}
	if err := json.Unmarshal(req.Body, &parsed); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "musat-web: invalid request body")
		return err
	}
	if musatHasToolList(parsed.Tools) {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Muse Web does not support OpenAI function tools")
		return proxy.UpstreamFailure(http.StatusBadRequest, "Muse Web does not support OpenAI function tools")
	}
	if musatHasToolList(parsed.Functions) {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Muse Web does not support legacy function tools")
		return proxy.UpstreamFailure(http.StatusBadRequest, "Muse Web does not support legacy function tools")
	}
	if model == "" {
		model = parsed.Model
	}
	if model == "" {
		model = "muse-chat"
	}
	mediaKind := musatMediaKind(model)
	stream := (req.IsStream || parsed.Stream) && mediaKind == ""

	var started bool
	var onDelta func(string)
	if stream {
		onDelta = func(delta string) {
			if !started {
				musatSSEHeaders(w)
				started = true
			}
			_ = writeSSE(w, musatStreamChunk(delta, model, nil))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}

	result, turnErr := musatBrowserTurn(ctx, accountKey, liveCookie, parsed.Messages, mediaKind, onDelta, musatCDPBrowser)
	if turnErr != nil {
		if started {
			_ = writeSSE(w, map[string]any{"error": map[string]any{"message": turnErr.Error()}})
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return turnErr
		}
		status := musatStatusForError(turnErr)
		code := musatCodeForError(turnErr)
		handlerutil.WriteJSONErrorCode(w, status, code, "musat-web: "+turnErr.Error())
		return proxy.UpstreamFailure(status, "musat-web: "+turnErr.Error())
	}

	if result.Media != nil {
		content := "data:" + result.Media.Mime + ";base64," + result.Media.B64
		handlerutil.WriteJSON(w, http.StatusOK, musatChatCompletion(content, model))
		return nil
	}

	if stream {
		if !started {
			musatSSEHeaders(w)
		}
		_ = writeSSE(w, musatStreamChunk("", model, "stop"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		return nil
	}
	handlerutil.WriteJSON(w, http.StatusOK, musatChatCompletion(result.Text, model))
	return nil
}

func musatHasToolList(raw any) bool {
	if raw == nil {
		return false
	}
	list, ok := raw.([]any)
	if !ok {
		return true
	}
	return len(list) > 0
}

func musatChatCompletion(content, model string) map[string]any {
	return map[string]any{
		"id":      fmt.Sprintf("chatcmpl-muw-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": content},
			"finish_reason": "stop",
			"logprobs":      nil,
		}},
		"usage": map[string]any{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
	}
}

func musatStreamChunk(content, model string, finishReason any) map[string]any {
	delta := map[string]any{}
	if content != "" {
		delta["content"] = content
	}
	return map[string]any{
		"id":      fmt.Sprintf("chatcmpl-muw-%d", time.Now().UnixNano()),
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finishReason,
		}},
	}
}

func musatSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
}
