// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubStore serves fixed policies per scope, so the middleware can be tested
// without a database.
type stubStore struct {
	byScope map[string][]policy
}

func (s stubStore) ListGuardrailPolicies(scope, scopeID string) ([]policy, error) {
	return s.byScope[scope+":"+scopeID], nil
}

func jsonStore(cfg string) stubStore {
	return stubStore{byScope: map[string][]policy{
		"global:": {{Config: cfg}},
	}}
}

// runMiddleware pushes a body through the tap and reports what the next
// handler saw.
func runMiddleware(t *testing.T, store PolicyStore, body string) (status int, seen string, audits int) {
	t.Helper()

	var seenBody string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("downstream read: %v", err)
		}
		seenBody = string(b)
		w.WriteHeader(http.StatusOK)
	})

	handler := Inbound(store, func(Decision, Target) { audits++ }, nil)(next)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, seenBody, audits
}

func chatBody(content string) string {
	return `{"model":"claude-sonnet","messages":[{"role":"user","content":"` + content + `"}]}`
}

// TestInboundIsNoOpWithoutPolicy is the backward-compatibility guarantee: an
// install that never configured guardrails must pass traffic through byte for
// byte.
func TestInboundIsNoOpWithoutPolicy(t *testing.T) {
	empty := stubStore{byScope: map[string][]policy{}}
	body := chatBody("my email is bob@corp.io and card 4111111111111111")

	status, seen, audits := runMiddleware(t, empty, body)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if seen != body {
		t.Errorf("body was rewritten with no policy configured:\n got %s\nwant %s", seen, body)
	}
	if audits != 0 {
		t.Errorf("audited %d decisions with no policy configured", audits)
	}
}

// TestInboundOversizedBodyIsRejectedWithPolicy pins the fail-closed contract: a
// body over maxScanBody cannot be inspected, so a key with a configured policy
// gets a 413 instead of an unscanned delivery. Declared and unknown (chunked)
// lengths both take that branch.
func TestInboundOversizedBodyIsRejectedWithPolicy(t *testing.T) {
	const tailMarker = "tail-marker-9r-beyond-the-cap"
	body := chatBody(strings.Repeat("a", maxScanBody) + tailMarker)
	store := jsonStore(`{"detectors":["pii"],"action":"log_only"}`)

	for _, tc := range []struct {
		name   string
		length int64
	}{
		{name: "declared length", length: int64(len(body))},
		{name: "unknown length", length: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ran = true
				w.WriteHeader(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.ContentLength = tc.length
			rec := httptest.NewRecorder()
			Inbound(store, nil, nil)(next).ServeHTTP(rec, req)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413", rec.Code)
			}
			if ran {
				t.Error("an oversize body reached the handler while a guardrail policy is active")
			}
		})
	}
}

// TestInboundOversizedBodyIsForwardedWithoutPolicy keeps the historical
// behaviour for an install that never configured guardrails: nothing to bypass,
// so the body is delivered byte for byte.
func TestInboundOversizedBodyIsForwardedWithoutPolicy(t *testing.T) {
	// The marker sits past the cap, so a test that only proved "the handler got
	// something" would still pass while the tail was dropped.
	const tailMarker = "tail-marker-9r-beyond-the-cap"
	body := chatBody(strings.Repeat("a", maxScanBody) + tailMarker)
	store := stubStore{byScope: map[string][]policy{}}

	for _, tc := range []struct {
		name   string
		length int64
	}{
		{name: "declared length", length: int64(len(body))},
		{name: "unknown length", length: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []byte
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatalf("downstream read: %v", err)
				}
				seen = b
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.ContentLength = tc.length
			Inbound(store, nil, nil)(next).ServeHTTP(httptest.NewRecorder(), req)

			if len(seen) != len(body) {
				t.Fatalf("handler saw %d bytes, want %d", len(seen), len(body))
			}
			if !bytes.Equal(seen, []byte(body)) {
				t.Error("oversized body was modified in transit")
			}
			at := bytes.Index(seen, []byte(tailMarker))
			if at <= maxScanBody {
				t.Errorf("tail marker at %d, want past the %d-byte cap", at, maxScanBody)
			}
		})
	}
}

// TestInboundLogOnlyPassesUnchanged proves log_only observes without touching
// the request — the safe default an operator enables first.
func TestInboundLogOnlyPassesUnchanged(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"log_only"}`)
	body := chatBody("my email is bob@corp.io")

	status, seen, audits := runMiddleware(t, store, body)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if seen != body {
		t.Error("log_only rewrote the body; it must only observe")
	}
	if audits != 1 {
		t.Errorf("audits = %d, want 1", audits)
	}
}

// TestInboundBlockStopsTheRequest proves a blocked request never reaches the
// provider-facing handler at all.
func TestInboundBlockStopsTheRequest(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"block"}`)
	status, seen, audits := runMiddleware(t, store, chatBody("my email is bob@corp.io"))

	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if seen != "" {
		t.Errorf("the downstream handler ran with body %q; a blocked request must not reach it", seen)
	}
	if audits != 1 {
		t.Errorf("audits = %d, want 1", audits)
	}
}

// TestInboundMaskRewritesBeforeDispatch is the core mask contract: the handler
// downstream must receive the redacted text, so the secret never leaves the
// gateway.
func TestInboundMaskRewritesBeforeDispatch(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"mask"}`)
	status, seen, _ := runMiddleware(t, store, chatBody("my email is bob@corp.io"))

	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if strings.Contains(seen, "bob@corp.io") {
		t.Errorf("mask left the address in the dispatched body: %s", seen)
	}
	if !strings.Contains(seen, "[REDACTED]") {
		t.Errorf("mask did not redact anything: %s", seen)
	}
	// The rewritten body must still be valid JSON carrying the same model,
	// or the provider request breaks.
	var decoded map[string]any
	if err := json.Unmarshal([]byte(seen), &decoded); err != nil {
		t.Fatalf("rewritten body is not valid JSON: %v", err)
	}
	if decoded["model"] != "claude-sonnet" {
		t.Errorf("rewritten body lost the model: %v", decoded)
	}
}

// TestInboundRejectsNonJSONBodyWithPolicy proves a body the scanner cannot walk
// is not delivered uninspected while a policy is active: multipart uploads and
// proxy relays on a guarded key are refused with a clear 4xx instead.
func TestInboundRejectsNonJSONBodyWithPolicy(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"block"}`)
	const body = "not json at all, just bytes"

	status, seen, audits := runMiddleware(t, store, body)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a non-JSON body on a guarded key", status)
	}
	if seen != "" {
		t.Errorf("unscannable body reached the handler: %q", seen)
	}
	if audits != 0 {
		t.Errorf("audited %d decisions for a non-scannable body", audits)
	}
}

// TestInboundForwardsNonJSONBodyWithoutPolicy keeps the historical pass-through:
// with no policy configured, the tap must not become the thing that breaks
// multipart uploads or proxy relays.
func TestInboundForwardsNonJSONBodyWithoutPolicy(t *testing.T) {
	store := stubStore{byScope: map[string][]policy{}}
	const body = "not json at all, just bytes"

	status, seen, audits := runMiddleware(t, store, body)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 for a non-JSON body", status)
	}
	if seen != body {
		t.Errorf("non-JSON body was altered: %q", seen)
	}
	if audits != 0 {
		t.Errorf("audited %d decisions for a non-scannable body", audits)
	}
}

// TestInboundRestoresReadableBody proves the handler downstream gets a working
// body stream, not one already drained by the scanner.
func TestInboundRestoresReadableBody(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"mask"}`)

	var reads int
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Errorf("downstream read: %v", err)
		}
		reads++
		w.WriteHeader(http.StatusOK)
	})
	handler := Inbound(store, nil, nil)(next)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		bytes.NewReader([]byte(chatBody("mail bob@corp.io"))))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if reads != 1 {
		t.Fatalf("downstream handler ran %d times, want 1", reads)
	}
}

// TestInboundKillSwitchStopsEnforcement is the property an operator needs when
// a false positive starts blocking real traffic: turning the switch off must
// take effect without deleting the policy, which would take the audit trail
// with it.
func TestInboundKillSwitchStopsEnforcement(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"block"}`)
	body := chatBody("my email is bob@corp.io")

	status, seen, audits := runMiddlewareWithSwitch(t, store, body, func() bool { return false })
	if status != http.StatusOK {
		t.Errorf("status = %d, want 200: a disabled switch must not block", status)
	}
	if seen != body {
		t.Errorf("body was rewritten while disabled:\n got %s\nwant %s", seen, body)
	}
	if audits != 0 {
		t.Errorf("recorded %d decisions while disabled", audits)
	}
}

// TestInboundSwitchOnByDefault guards the other direction. A policy row is an
// explicit operator decision, so a settings row that was never written must not
// read as "off" and silently discard it.
func TestInboundSwitchOnByDefault(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"block"}`)

	status, _, audits := runMiddlewareWithSwitch(t, store, chatBody("my email is bob@corp.io"), nil)
	if status == http.StatusOK {
		t.Error("a nil switch must mean enabled; a configured policy cannot be ignored by omission")
	}
	if audits != 1 {
		t.Errorf("audits = %d, want 1", audits)
	}
}

// runMiddlewareWithSwitch is runMiddleware with the global kill-switch attached.
func runMiddlewareWithSwitch(t *testing.T, store PolicyStore, body string, sw Switch) (status int, seen string, audits int) {
	t.Helper()

	var seenBody string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("downstream read: %v", err)
		}
		seenBody = string(b)
		w.WriteHeader(http.StatusOK)
	})

	handler := Inbound(store, func(Decision, Target) { audits++ }, sw)(next)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, seenBody, audits
}

// TestSwitchDefaultsOn covers the Switch contract itself: a nil switch is on,
// and a reading error never disables enforcement.
func TestSwitchDefaultsOn(t *testing.T) {
	if !Switch(nil).Enabled() {
		t.Error("a nil switch must read as enabled")
	}
	if !Switch(func() bool { return true }).Enabled() {
		t.Error("a switch returning true must read as enabled")
	}
	if Switch(func() bool { return false }).Enabled() {
		t.Error("a switch returning false must read as disabled")
	}
}

// TestInboundResolvesModelScopedPolicy pins the scope of the inbound lookup to
// the model the request names. Resolving before the body is read leaves a
// model-scoped policy unconsulted, so a client can pick a model to skip the
// filter configured for it (F-807f41c0bc).
func TestInboundResolvesModelScopedPolicy(t *testing.T) {
	store := stubStore{byScope: map[string][]policy{
		"model:claude-sonnet": {{Config: `{"detectors":["pii"],"action":"block"}`}},
	}}
	status, seen, audits := runMiddleware(t, store, chatBody("my email is bob@corp.io"))
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a model-scoped block policy (downstream saw %q)", status, seen)
	}
	if audits != 1 {
		t.Errorf("audits = %d, want 1", audits)
	}
}

// errStore fails every policy lookup, standing in for an unreadable database.
type errStore struct{ err error }

func (s errStore) ListGuardrailPolicies(string, string) ([]policy, error) { return nil, s.err }

// TestInboundPolicyLookupErrorFailsClosed: a store that cannot be read is not
// permission to forward the body unscanned. 503 (not 4xx) because the request
// itself is fine; both resolver modes take the same branch.
func TestInboundPolicyLookupErrorFailsClosed(t *testing.T) {
	for _, chain := range []string{"0", "1"} {
		t.Run("chain="+chain, func(t *testing.T) {
			t.Setenv("9ROUTERX_GUARDRAIL_CHAIN", chain)
			ran := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ran = true
				w.WriteHeader(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody("hello")))
			rec := httptest.NewRecorder()
			Inbound(errStore{err: errors.New("database unavailable")}, nil, nil)(next).ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", rec.Code)
			}
			if ran {
				t.Error("request reached the handler after a policy lookup error")
			}
		})
	}
}

// errReader fails on the first read, standing in for a broken client stream.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// TestInboundUnreadableBodyFailsClosed: a body that cannot be read cannot be
// scanned, so a guarded key gets a 4xx instead of a delivery.
func TestInboundUnreadableBodyFailsClosed(t *testing.T) {
	store := jsonStore(`{"detectors":["pii"],"action":"block"}`)
	ran := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran = true
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Body = io.NopCloser(errReader{})
	req.ContentLength = 16
	rec := httptest.NewRecorder()
	Inbound(store, nil, nil)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if ran {
		t.Error("unreadable body reached the handler while a guardrail policy is active")
	}
}

// TestMalformedPolicyConfigIsLoggedWhenSkipped: skipping a malformed row keeps
// the gateway up, but it must be visible in the log or an operator believes a
// policy is enforced when it is silently ignored. Both resolver modes.
func TestMalformedPolicyConfigIsLoggedWhenSkipped(t *testing.T) {
	for _, chain := range []string{"0", "1"} {
		t.Run("chain="+chain, func(t *testing.T) {
			t.Setenv("9ROUTERX_GUARDRAIL_CHAIN", chain)
			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })

			store := stubStore{byScope: map[string][]policy{
				"global:": {{Config: `{not json`}},
			}}
			guard, err := ResolveChain(store, Target{})
			if err != nil {
				t.Fatalf("ResolveChain: %v", err)
			}
			if guard.Enabled() {
				t.Fatal("a malformed policy must not enable a guardrail")
			}
			if !strings.Contains(buf.String(), "malformed policy config") {
				t.Fatalf("malformed policy was skipped silently; log = %q", buf.String())
			}
		})
	}
}
