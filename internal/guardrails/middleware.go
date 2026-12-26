// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import (
	"bytes"
	json "encoding/json/v2"
	"io"
	"net/http"
	"strings"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/middleware"
)

// maxScanBody caps how much of a request body is read for scanning. A larger
// body cannot be inspected without buffering it, so the tap decides by policy:
// with a guardrail policy configured for the key it rejects the request, and
// only with no policy at all does it forward the body unscanned (there is
// nothing to bypass in that case).
const maxScanBody = 8 << 20 // 8 MiB

// Fail-closed responses. Each one is written only when a policy is actually
// configured for the request: an unguarded install keeps the historical
// pass-through behaviour.
const (
	guardrailTooLargeMessage    = "Request body exceeds the guardrail scan limit for a key with an active guardrail policy. Send a smaller body, or disable the policy for this key."
	guardrailUnscannableMessage = "Request body is not scannable JSON while a guardrail policy is active for this key. Multipart and raw uploads are not supported on guarded keys."
	guardrailUnreadableMessage  = "Request body could not be read while a guardrail policy is active for this key; the request was not forwarded."
	guardrailUnavailableMessage = "Guardrail policy could not be resolved; the request was not forwarded."
)

// policyActive reports whether an enabled guardrail policy resolves for the
// target, and whether the policy store could be read at all.
func policyActive(store PolicyStore, target Target) (bool, error) {
	guard, err := ResolveChain(store, target)
	if err != nil {
		return false, err
	}
	return guard.Enabled(), nil
}

// rejectUnscannable writes the fail-closed response for a body the tap could not
// inspect and reports true. It reports false when no policy is configured, so
// the caller keeps the historical forward-unscanned behaviour.
func rejectUnscannable(w http.ResponseWriter, store PolicyStore, target Target, status int, message string) bool {
	active, err := policyActive(store, target)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, guardrailUnavailableMessage)
		return true
	}
	if !active {
		return false
	}
	handlerutil.WriteJSONError(w, status, message)
	return true
}

// joinReadCloser reattaches the unread remainder of a request body to the
// prefix already consumed for a size check, while keeping the original Close.
// The server closes the body after the handler returns, so the wrapper must
// forward that call rather than swallow it.
type joinReadCloser struct {
	io.Reader
	io.Closer
}

// Audit records a decision that was taken. Implementations must be
// non-blocking: an audit sink that stalls cannot stall the gateway.
type Audit func(Decision, Target)

// Inbound scans the request body for policy violations before the handler
// sees it.
//
// It is a no-op unless a policy resolves to an enabled engine for this key and
// model, so an install that never configured guardrails pays one policy lookup
// and nothing else. When it does act, it either rejects the request or hands
// the next handler a rewritten body — the rewrite is the point of a mask
// action, so the body must be replaced rather than merely inspected.
func Inbound(store PolicyStore, audit Audit, sw Switch) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !sw.Enabled() {
				next.ServeHTTP(w, r)
				return
			}
			target := Target{APIKeyID: apiKeyID(r)}
			// Nothing to scan without a body, and the policy lookup alone has
			// nothing to act on.
			if r.Body == nil || r.ContentLength == 0 {
				next.ServeHTTP(w, r)
				return
			}

			// A body whose declared size exceeds the cap cannot be scanned.
			// Forwarding it unscanned would let a guarded key bypass its
			// policy with one large Content-Length, so a configured policy
			// turns it into a 413 instead.
			if r.ContentLength > maxScanBody {
				if rejectUnscannable(w, store, target, http.StatusRequestEntityTooLarge, guardrailTooLargeMessage) {
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			body, err := io.ReadAll(io.LimitReader(r.Body, maxScanBody+1))
			if err != nil {
				// An unreadable body cannot be scanned. Without a policy the
				// real handler still owns the error; with one, fail closed.
				if rejectUnscannable(w, store, target, http.StatusBadRequest, guardrailUnreadableMessage) {
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if len(body) == 0 {
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}
			if int64(len(body)) > maxScanBody {
				// The length was unknown (chunked upload) and the body is over
				// the cap. Without a policy, put the consumed prefix back in
				// front of the live stream so the handler receives it byte for
				// byte; with one, reject rather than deliver it unscanned.
				if rejectUnscannable(w, store, target, http.StatusRequestEntityTooLarge, guardrailTooLargeMessage) {
					return
				}
				r.Body = joinReadCloser{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
				next.ServeHTTP(w, r)
				return
			}
			_ = r.Body.Close()

			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				// Non-JSON body (a proxy relay, a raw upload) has no text
				// structure to walk. Without a policy the handler owns it;
				// with one, an uninspectable body must not be delivered.
				if rejectUnscannable(w, store, target, http.StatusBadRequest, guardrailUnscannableMessage) {
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}

			// The model is only known once the body is parsed; resolving before
			// that would silently skip model-scoped policies (F-807f41c0bc).
			if model, ok := payload["model"].(string); ok {
				target.Model = model
			}
			// A14: with chaining on, every matching guardrail across the scope
			// chain runs in order (strictest action wins); off, this resolves to
			// the single most-specific engine — the historical behaviour.
			guard, err := ResolveChain(store, target)
			if err != nil {
				// Fail closed: an unreadable policy store is not permission to
				// deliver the body unscanned. 503, not 4xx: the request itself
				// is fine.
				handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, guardrailUnavailableMessage)
				return
			}
			if !guard.Enabled() {
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}

			scanned, decision := guard.ScanJSON(payload)
			if decision.Action == ActionAllow {
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}

			if audit != nil {
				audit(*decision, target)
			}
			if decision.Blocked() {
				handlerutil.WriteJSONError(
					w, http.StatusBadRequest,
					guardrailBlockMessage(decision),
				)
				return
			}
			if !decision.WasMutated() {
				// A log_only or warn policy fires without changing any value, and
				// re-marshalling an unchanged payload is not free: the JSON is
				// re-encoded from a Go map, so key order follows map iteration and
				// the provider receives a body that differs from the client's byte
				// for byte even though nothing was masked.
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}

			rewritten, err := json.Marshal(scanned)
			if err != nil {
				// The scan mutated the payload into something that will not
				// re-marshal. Failing closed here would be a lie about what
				// the content was; pass the original through and let the
				// provider see unmasked data only if it really cannot be
				// encoded, which the handler will reject anyway.
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(rewritten))
			r.ContentLength = int64(len(rewritten))
			r.Header.Set("Content-Length", itoa(len(rewritten)))
			next.ServeHTTP(w, r)
		})
	}
}

// guardrailBlockMessage names the offending schema fields in the 400 response.
// A schema mismatch is not a secret: the client sent those fields and needs
// to know which one violated the configured shape. Other detectors keep the
// original generic wording.
func guardrailBlockMessage(d *Decision) string {
	const generic = "Request blocked by a configured guardrail policy."
	if d == nil {
		return generic
	}
	var fields []string
	for _, f := range d.Findings {
		if f.Detector == "json_schema" && f.Entity != "" {
			fields = append(fields, f.Entity)
		}
	}
	if len(fields) == 0 {
		return generic
	}
	return generic + " Invalid fields: " + strings.Join(fields, "; ") + "."
}

// apiKeyID reads the authenticated key id without importing the middleware
// package's auth types into this package's public surface.
func apiKeyID(r *http.Request) string {
	if k := middleware.GetAuthenticatedApiKey(r); k != nil {
		return k.ID
	}
	return ""
}

// itoa is strconv.Itoa without the import; the value is a body length.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
