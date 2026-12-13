// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
// Ported from github.com/decolua/9router open-sse (MIT), muse-web executor (1742745).
package executor

import (
	"strings"

	json "encoding/json/v2"
)

// DOM selectors and in-page scripts for the muse.ai web client, ported
// verbatim from upstream muse-web/dom.js. All knowledge about the page
// structure lives here; when muse.ai ships a UI change this is normally the
// only file that needs updating. Scripts return JSON-serialisable values and
// never throw (errors are reported in the payload).
const (
	musatDOMInput        = "textarea"
	musatDOMAgentBubble  = `div[class*="hatch-agent-bubble-bg"]`
	musatDOMAttachment   = `[data-testid^="hatch-chat-attachment-presentation-"]`
	musatDOMStopButton   = `button[aria-label*="Stop" i]`
	musatDOMApprovalCard = `[data-testid="hatch-inline-approval-card"]`
	musatDOMFileInput    = `input[type="file"]`
)

// Hint lists the executor matches against the page text.
var (
	musatLoginHints = []string{"log in", "sign in", "create an account", "use another account"}
	musatQuotaHints = []string{"out of credits", "usage limit", "limit reached", "token limit"}
	musatStallHints = []string{"Still sending", "Connecting..."}
)

// musatPageState is upstream PAGE_STATE: readiness probe for /thread/new.
const musatPageState = `(() => {
  const body = document.body ? document.body.innerText : '';
  const hydration = document.querySelector('[data-hatch-shell-hydration-state]');
  return {
    ready: document.readyState === 'complete' && !!document.querySelector("textarea")
           && (!hydration || hydration.getAttribute('data-hatch-shell-hydration-state') === 'hydrated')
           && !body.includes('Connecting...'),
    hasInput: !!document.querySelector("textarea"),
    path: location.pathname,
    head: body.slice(0, 800),
  };
})()`

// musatChatState is upstream CHAT_STATE: a conversation snapshot used to
// detect new output after sending.
const musatChatState = `(() => {
  const scrollers = [...document.querySelectorAll('*')].filter(e => {
    const s = getComputedStyle(e);
    return (s.overflowY === 'auto' || s.overflowY === 'scroll') && e.scrollHeight > e.clientHeight + 50;
  });
  scrollers.forEach(e => { e.scrollTop = e.scrollHeight; });
  const bubbles = [...document.querySelectorAll("div[class*=\"hatch-agent-bubble-bg\"]")];
  const last = bubbles.length ? (bubbles[bubbles.length - 1].innerText || '').trim() : '';
  const atts = [...document.querySelectorAll("[data-testid^=\"hatch-chat-attachment-presentation-\"]")].map(a => {
    const v = a.querySelector('video'), i = a.querySelector('img');
    const m = v || i;
    return {
      tid: a.getAttribute('data-testid') || '',
      kind: v ? 'video' : (i ? 'image' : 'unknown'),
      src: m ? (m.currentSrc || m.src || '') : '',
      w: m ? (m.videoWidth || m.naturalWidth || 0) : 0,
      h: m ? (m.videoHeight || m.naturalHeight || 0) : 0,
    };
  });
  const tail = document.body ? document.body.innerText.slice(-600) : '';
  return { agentCount: bubbles.length, lastText: last,
            generating: !!document.querySelector("button[aria-label*=\"Stop\" i]"),
            approval: !!document.querySelector("[data-testid=\"hatch-inline-approval-card\"]"),
            attachments: atts, tail };
})()`

// musatDenyApprovals is upstream DENY_APPROVALS: click "Deny" on every pending
// approval card so the agent carries on without the action (and the result
// stays private instead of becoming a public link).
const musatDenyApprovals = `(() => {
  const denied = [];
  for (const card of document.querySelectorAll("[data-testid=\"hatch-inline-approval-card\"]")) {
    const btn = [...card.querySelectorAll('button,[role=button]')]
      .find(b => /^(deny|decline|reject|don.t allow)$/i.test((b.innerText || '').trim()));
    if (btn && !btn.disabled) {
      btn.click();
      denied.push(card.getAttribute('aria-label') || 'approval request');
    }
  }
  return denied;
})()`

// musatLastBubbleMedia is upstream LAST_BUBBLE_MEDIA: media links delivered as
// a text bubble / anchor / <video> element rather than an inline attachment.
const musatLastBubbleMedia = `(() => {
  const bubbles = [...document.querySelectorAll("div[class*=\"hatch-agent-bubble-bg\"]")];
  const b = bubbles.length ? bubbles[bubbles.length - 1] : null;
  if (!b) return { links: [], html: '' };
  const urls = [];
  const push = (u) => { if (u && !urls.includes(u)) urls.push(u); };
  b.querySelectorAll('video, source').forEach(m => push(m.currentSrc || m.src || ''));
  b.querySelectorAll('a[href]').forEach(a => push(a.href || ''));
  b.querySelectorAll('img').forEach(m => push(m.currentSrc || m.src || ''));
  const text = b.innerText || '';
  const re = /https?:\/\/[^\s)<>"']+/g;
  let mm; while ((mm = re.exec(text))) push(mm[0]);
  return { links: urls, html: (b.outerHTML || '').slice(0, 2000) };
})()`

// Placeholders the script builders replace once, in the template itself. A
// user value that happens to contain a token is inserted after the first
// occurrence has already been consumed, so it can never be re-substituted.
const (
	musatTextPlaceholder     = "__MUSAT_TEXT__"
	musatB64Placeholder      = "__MUSAT_B64__"
	musatMimePlaceholder     = "__MUSAT_MIME__"
	musatFilenamePlaceholder = "__MUSAT_FILENAME__"
	musatURLPlaceholder      = "__MUSAT_URL__"
)

// musatFillInputTemplate is upstream fillInputScript before the text is
// JSON-quoted in: the native setter makes React pick the value up.
const musatFillInputTemplate = `(() => {
  const ta = document.querySelector("textarea");
  if (!ta) return { ok: false, err: 'no-input' };
  ta.focus();
  const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
  setter.call(ta, __MUSAT_TEXT__);
  ta.dispatchEvent(new Event('input', { bubbles: true }));
  return { ok: true, len: ta.value.length };
})()`

// musatClickSend is upstream CLICK_SEND.
const musatClickSend = `(() => {
  const btn = [...document.querySelectorAll('button,[role=button]')]
    .filter(b => b.offsetParent !== null)
    .find(b => /send|发送/i.test((b.getAttribute('aria-label') || '') + ' ' + (b.getAttribute('data-testid') || '')));
  if (!btn) return 'missing';
  if (btn.disabled) return 'disabled';
  btn.click();
  return 'clicked';
})()`

// musatInputEmpty is upstream INPUT_EMPTY.
const musatInputEmpty = `!(document.querySelector("textarea") || { value: '' }).value`

// musatAttachFileTemplate is upstream attachFileScript before its three values
// are quoted in.
const musatAttachFileTemplate = `(() => {
  try {
    const input = document.querySelector("input[type=\"file\"]");
    if (!input) return { ok: false, err: 'no-file-input' };
    const bin = atob(__MUSAT_B64__);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    const dt = new DataTransfer();
    dt.items.add(new File([bytes], __MUSAT_FILENAME__, { type: __MUSAT_MIME__ }));
    input.files = dt.files;
    input.dispatchEvent(new Event('change', { bubbles: true }));
    return { ok: true };
  } catch (e) { return { ok: false, err: String(e) }; }
})()`

// musatFetchAsBase64Template is upstream fetchAsBase64Script before the URL is
// quoted in: fetch a (possibly blob:) URL in page context and return base64.
const musatFetchAsBase64Template = `(async () => {
  try {
    const r = await fetch(__MUSAT_URL__);
    const b = await r.blob();
    const buf = new Uint8Array(await b.arrayBuffer());
    let s = '';
    for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode.apply(null, buf.subarray(i, i + 0x8000));
    return { ok: true, mime: b.type || '', b64: btoa(s) };
  } catch (e) { return { ok: false, err: String(e) }; }
})()`

// musatJSQuote renders a Go string as a JS literal, the same job as the
// upstream q() helper (JSON.stringify).
func musatJSQuote(value string) string {
	quoted, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(quoted)
}

func musatFillInputScript(text string) string {
	return strings.Replace(musatFillInputTemplate, musatTextPlaceholder, musatJSQuote(text), 1)
}

func musatAttachFileScript(b64, mime, filename string) string {
	script := strings.Replace(musatAttachFileTemplate, musatB64Placeholder, musatJSQuote(b64), 1)
	script = strings.Replace(script, musatMimePlaceholder, musatJSQuote(mime), 1)
	return strings.Replace(script, musatFilenamePlaceholder, musatJSQuote(filename), 1)
}

func musatFetchAsBase64Script(url string) string {
	return strings.Replace(musatFetchAsBase64Template, musatURLPlaceholder, musatJSQuote(url), 1)
}
