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

	"github.com/yanstd888/9routerx/internal/browserfetch"
	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/webexec"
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

var (
	musatResolveBrowser = browserfetch.Resolve
	musatNewAllocator   = chromedp.NewExecAllocator
)

func (r *musatCDPRunner) Open(ctx context.Context, key, cookieHeader string) (musatBrowserPage, error) {
	executable, err := musatResolveBrowser(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, musatErrorf(musatErrUnavailable,
			"Muse Web could not resolve Chrome via CHROME_PATH, system PATH or standard locations, browser-runtime, or Chrome for Testing download (opt out with BROWSER_AUTO_DOWNLOAD=false): %v", err)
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
		allocCtx, cancelAlloc := musatNewAllocator(context.Background(),
			chromedp.ExecPath(executable),
			chromedp.Headless,
			chromedp.NoSandbox,
			chromedp.Flag("disable-dev-shm-usage", true),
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
		if _, err := chromedp.Call(p.ctx, network.SetCookie, musatCookieParams(pair[0], pair[1])); err != nil {
			return musatErrorf(musatErrUpstream, "seed muse.ai cookies: %v", err)
		}
	}
	return nil
}

// musatCookieParams scopes one seeded cookie. The __Host- prefix requires a
// host-only cookie with Path=/ and Secure: any Domain attribute makes Chrome
// discard it, so those get the origin URL instead of a domain. Ordinary cookies
// stay subdomain-wide.
func musatCookieParams(name, value string) network.SetCookieParams {
	secure, httpOnly := true, false
	params := network.SetCookieParams{
		Name:     name,
		Value:    value,
		Domain:   ".muse.ai",
		Path:     "/",
		Secure:   &secure,
		HTTPOnly: &httpOnly,
		SameSite: network.CookieSameSiteLax,
	}
	if strings.HasPrefix(name, "__Host-") {
		params.Domain = ""
		params.URL = musatSite
	}
	return params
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

// musatImageClient fetches client-supplied image refs. The safe transport
// refuses private, loopback and link-local targets, so a ref URL cannot turn
// the gateway into a probe of its own network (metadata endpoints included).
var musatImageClient = &http.Client{Transport: proxy.NewSafeTransport()}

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
	resp, err := musatImageClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, constants.MaxUpstreamBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > constants.MaxUpstreamBodyBytes {
		// The ref is client-supplied, so the server behind it is too: cap the
		// read instead of buffering whatever it streams.
		return nil, fmt.Errorf("image ref exceeds %d bytes", constants.MaxUpstreamBodyBytes)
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

// ─── Media lane API ────────────────────────────────────────────────────────

// MusatMediaResult is one finished asset from the muse.ai media lane.
type MusatMediaResult struct {
	B64    string
	Mime   string
	Width  int
	Height int
}

// MusatMediaErrorKind classifies a media-lane failure at the package boundary,
// so the media handler can map it to an HTTP status without reaching into the
// executor's internal error types.
type MusatMediaErrorKind string

const (
	MusatMediaPolicy   MusatMediaErrorKind = "policy"
	MusatMediaAuth     MusatMediaErrorKind = "auth"
	MusatMediaQuota    MusatMediaErrorKind = "quota"
	MusatMediaTimeout  MusatMediaErrorKind = "timeout"
	MusatMediaUpstream MusatMediaErrorKind = "upstream"
)

// MusatMediaError is the media lane's exported error surface. Status and Code
// mirror the chat lane's mapping (quota 429, auth 401, timeout 504, upstream
// 502, policy 403).
type MusatMediaError struct {
	Kind    MusatMediaErrorKind
	Message string
}

func (e *MusatMediaError) Error() string { return e.Message }

// Status is the HTTP status the media handler should answer with.
func (e *MusatMediaError) Status() int {
	switch e.Kind {
	case MusatMediaPolicy:
		return http.StatusForbidden
	case MusatMediaAuth:
		return http.StatusUnauthorized
	case MusatMediaQuota:
		return http.StatusTooManyRequests
	case MusatMediaTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}

// Code is the machine-readable error code for the response body.
func (e *MusatMediaError) Code() string {
	switch e.Kind {
	case MusatMediaPolicy:
		return "muse_web_disabled"
	case MusatMediaAuth:
		return "muse_web_auth"
	case MusatMediaQuota:
		return "muse_web_quota"
	case MusatMediaTimeout:
		return "muse_web_timeout"
	default:
		return "muse_web_upstream"
	}
}

// musatMediaErrorFrom folds an internal error into the exported surface.
func musatMediaErrorFrom(err error) error {
	var me *musatWebError
	if errors.As(err, &me) {
		kind := MusatMediaUpstream
		switch me.kind {
		case musatErrAuth:
			kind = MusatMediaAuth
		case musatErrQuota:
			kind = MusatMediaQuota
		case musatErrTimeout:
			kind = MusatMediaTimeout
		}
		return &MusatMediaError{Kind: kind, Message: me.msg}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &MusatMediaError{Kind: MusatMediaTimeout, Message: err.Error()}
	}
	return &MusatMediaError{Kind: MusatMediaUpstream, Message: err.Error()}
}

// buildMusatMediaPrompt is upstream buildMediaPrompt: the media request is a
// normal chat sentence with the verb and the size/duration hints in front.
func buildMusatMediaPrompt(prompt, kind, size string, seconds float64, hasImage bool) string {
	var hints []string
	if size != "" {
		hints = append(hints, "aspect ratio "+size)
	}
	if seconds > 0 {
		hints = append(hints, fmt.Sprintf("%g seconds long", seconds))
	}
	verb := "Generate an image"
	if kind == "video" {
		if hasImage {
			verb = "Animate the attached image into a video"
		} else {
			verb = "Generate a video"
		}
	}
	suffix := ""
	if len(hints) > 0 {
		suffix = " (" + strings.Join(hints, ", ") + ")"
	}
	return verb + suffix + ": " + prompt
}

// musatInputImageRef turns the video lane's image input into a reference the
// attach script can resolve: a URL or data URL passes through, bare base64 is
// wrapped as a PNG data URL.
func musatInputImageRef(image string) string {
	trimmed := strings.TrimSpace(image)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return trimmed
	}
	return "data:image/png;base64," + trimmed
}

// GenerateMusatMedia runs the media half of the muse.ai browser executor:
// one fresh thread per asset, the upstream media prompt, and the generated
// attachment downloaded in-page as base64. kind is "image" or "video"; image
// is an optional base64/URL attachment for video; n loops image turns only.
// Both gates must be ON, exactly like the chat lane.
func GenerateMusatMedia(ctx context.Context, reference *http.Client, cookieRaw, prompt, kind, size string, seconds float64, image string, n int) ([]MusatMediaResult, error) {
	if !WebExecutorsEnabled() {
		return nil, &MusatMediaError{Kind: MusatMediaPolicy,
			Message: "musat-web is disabled by policy (enable Web Executors globally in the dashboard, or set ENABLE_WEB_EXECUTORS=true)"}
	}
	if !MusatWebEnabled() {
		return nil, &MusatMediaError{Kind: MusatMediaPolicy,
			Message: "musat-web is disabled (set MUSE_WEB_ENABLED=true to enable)"}
	}
	if kind != "image" && kind != "video" {
		return nil, &MusatMediaError{Kind: MusatMediaUpstream,
			Message: "musat-web supports image and video generation only"}
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, &MusatMediaError{Kind: MusatMediaUpstream,
			Message: "prompt is required for media generation"}
	}
	cookie, complete := parseMusatCookie(cookieRaw)
	if cookie == "" || !complete {
		return nil, &MusatMediaError{Kind: MusatMediaAuth,
			Message: "musat-web: paste the hatch_sess cookie value or the full DevTools cookie line from muse.ai"}
	}
	if reference == nil {
		reference = http.DefaultClient
	}
	liveCookie := cachedMusatCookie(ctx, reference, cookie)
	accountKey := sha256Hex(cookie)

	mediaPrompt := buildMusatMediaPrompt(prompt, kind, size, seconds, musatInputImageRef(image) != "")
	content := any(mediaPrompt)
	if ref := musatInputImageRef(image); ref != "" {
		content = []any{
			map[string]any{"type": "text", "text": mediaPrompt},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": ref}},
		}
	}

	iterations := 1
	if kind == "image" {
		iterations = max(1, n)
	}
	results := make([]MusatMediaResult, 0, iterations)
	for i := 0; i < iterations; i++ {
		if err := ctx.Err(); err != nil {
			return nil, musatMediaErrorFrom(err)
		}
		turn, err := musatBrowserTurn(ctx, accountKey, liveCookie,
			[]musatPromptMessage{{Role: "user", Content: content}}, kind, nil, musatCDPBrowser)
		if err != nil {
			return nil, musatMediaErrorFrom(err)
		}
		if turn.Media == nil {
			return nil, &MusatMediaError{Kind: MusatMediaUpstream,
				Message: "muse.ai returned no " + kind + " asset"}
		}
		results = append(results, MusatMediaResult{
			B64: turn.Media.B64, Mime: turn.Media.Mime,
			Width: turn.Media.Width, Height: turn.Media.Height,
		})
	}
	return results, nil
}
