// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/proxy"
)

func envelopeResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

// The plan gateway reports drain conditions inside a 200 envelope instead of
// failing the request. Each one has to reach the shared classifier as the
// status it already understands, otherwise a drained or gated connection stays
// eligible and keeps swallowing requests.
func TestZcodeEnvelopeError_mapsDrainCodesToAccountScopedStatuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"quota exhausted 1005", `{"code":1005,"msg":"exceed quota limit","logid":"x"}`, http.StatusTooManyRequests},
		{"grant spent 1113", `{"code":1113,"msg":"Insufficient balance or no resource package"}`, http.StatusTooManyRequests},
		{"model concurrency 3009", `{"code":3009,"msg":"model concurrency limit exceeded"}`, http.StatusTooManyRequests},
		{"account concurrency 3008", `{"code":3008,"msg":"user concurrency limit exceeded"}`, http.StatusTooManyRequests},
		{"identity gate 3012", `{"code":3012,"msg":"request has been blocked due to unusual activity."}`, http.StatusForbidden},
	} {
		_, status, _, isErr := zcodeEnvelopeError(envelopeResponse(http.StatusOK, tc.body))
		if !isErr {
			t.Errorf("%s: envelope not detected as an error", tc.name)
			continue
		}
		if status != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, status, tc.want)
		}
	}
}

// A real completion and a concurrency code that the retry path consumes must
// both pass through with their body intact.
func TestZcodeEnvelopeError_passesThroughRealResponses(t *testing.T) {
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"PONG"}]}`
	buffered, status, _, isErr := zcodeEnvelopeError(envelopeResponse(http.StatusOK, body))
	if isErr {
		t.Fatalf("a real completion was reported as an error (status %d)", status)
	}
	if string(buffered) != body {
		t.Errorf("body not preserved: %q", buffered)
	}

	buffered, _, _, isErr = zcodeEnvelopeError(envelopeResponse(http.StatusTooManyRequests,
		`{"code":3009,"msg":"model concurrency limit exceeded"}`))
	if !isErr {
		t.Error("a 429 must stay an error for the caller")
	}
	if len(buffered) == 0 {
		t.Error("429 body was dropped")
	}
}

type zcodeTrackingBody struct {
	io.Reader
	closed bool
}

func (b *zcodeTrackingBody) Close() error {
	b.closed = true
	return nil
}

// TestZcodeReplayBodyKeepsFullUpstream pins the hand-back after the envelope
// check: the client must still read the whole body, and closing the replayed
// body must close the original upstream body.
func TestZcodeReplayBodyKeepsFullUpstream(t *testing.T) {
	original := &zcodeTrackingBody{Reader: strings.NewReader("rest-of-body")}
	body := zcodeReplayBody(original, []byte("prefix-"))
	all, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(all) != "prefix-rest-of-body" {
		t.Fatalf("replayed body = %q, want the prefix followed by the unread remainder", all)
	}
	if err := body.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !original.closed {
		t.Fatal("closing the replayed body did not close the upstream body")
	}
}

// The plan gateway has been observed to answer drained or gated accounts with
// a silent empty success: HTTP 200, {"code":0,"msg":"","logid":…}, and no
// completion body behind it, on the JSON lane and the event-stream lane alike.
// That shape must reach the fallback layer as the retryable 502 it acts on,
// not as a completion the empty-response probe later reports with a message
// that reads like a model fault.
func TestZcodeEnvelopeError_emptySuccessEnvelopeIsARetryableFault(t *testing.T) {
	for _, body := range []string{
		`{"code":0,"msg":"","logid":"20261211234524cb7fb09aeacc94e00f3e"}`,
		`{"code":0,"logid":"x"}`,
	} {
		buffered, status, _, isErr := zcodeEnvelopeError(envelopeResponse(http.StatusOK, body))
		if !isErr {
			t.Errorf("body %s: empty success envelope not detected as an error", body)
			continue
		}
		if status != http.StatusBadGateway {
			t.Errorf("body %s: status = %d, want %d (retryable)", body, status, http.StatusBadGateway)
		}
		if !strings.Contains(string(buffered), "empty success envelope") {
			t.Errorf("body %s: message does not name the condition: %s", body, buffered)
		}
	}
}

// An envelope that also carries an answer — whatever odd upstream emits one —
// must keep flowing to the completion handlers untouched.
func TestZcodeEnvelopeError_envelopeWithCompletionPassesThrough(t *testing.T) {
	for _, body := range []string{
		`{"code":0,"messages":[{"role":"assistant","content":"hi"}]}`,
		`{"code":0,"content":[{"type":"text","text":"PONG"}]}`,
	} {
		buffered, _, _, isErr := zcodeEnvelopeError(envelopeResponse(http.StatusOK, body))
		if isErr {
			t.Errorf("body %s: envelope carrying an answer was reported as an error", body)
		}
		if string(buffered) != body {
			t.Errorf("body %s: not preserved: %q", body, buffered)
		}
	}
}

// A success envelope without a `code` member at all is not the plan gateway's
// business envelope; the shared empty-response checks stay responsible for it.
func TestZcodeEnvelopeError_codelessBodyIsNotAnEnvelope(t *testing.T) {
	body := `{"msg":"","logid":"x"}`
	buffered, _, _, isErr := zcodeEnvelopeError(envelopeResponse(http.StatusOK, body))
	if isErr {
		t.Error("a code-less body was classified as an envelope error")
	}
	if string(buffered) != body {
		t.Errorf("body not preserved: %q", buffered)
	}
}

// IsZcodeEmptyEnvelopeError keys the chat failover loop's model-scoped
// cooldown, so it must match exactly the failures zcodeEnvelopeError
// classifies as the retryable 502 — and nothing else: the shared
// empty-response probe's generic 502 and ordinary upstream faults stay
// account-scoped.
func TestIsZcodeEmptyEnvelopeError_scopesOnlyTheEmptyEnvelope(t *testing.T) {
	envBody, envStatus, marker, _ := zcodeEnvelopeError(envelopeResponse(http.StatusOK,
		`{"code":0,"msg":"","logid":"20261211234524cb7fb09aeacc94e00f3e"}`))
	envErr := &proxy.UpstreamError{StatusCode: envStatus, Body: envBody, Marker: marker}
	if !IsZcodeEmptyEnvelopeError(envErr) {
		t.Error("the classified empty success envelope was not recognized")
	}
	// An upstream 502 whose body merely contains the words is not the
	// classified envelope: only the classifier's metadata marks it.
	lookalike := &proxy.UpstreamError{StatusCode: http.StatusBadGateway,
		Body: []byte(`{"error":{"message":"empty success envelope"}}`)}
	if IsZcodeEmptyEnvelopeError(lookalike) {
		t.Error("a raw upstream 502 carrying the words was scoped to the model")
	}
	// The generic "no completion" 502 the shared probe builds (no marker in
	// the message) must stay account-scoped.
	if IsZcodeEmptyEnvelopeError(proxy.UpstreamFailure(http.StatusBadGateway,
		"upstream answered 200 without a completion: the first choice carries no content, tool call or reasoning")) {
		t.Error("the generic empty-response 502 was scoped to the model")
	}
	if IsZcodeEmptyEnvelopeError(proxy.UpstreamFailure(http.StatusForbidden, "drained")) {
		t.Error("a non-502 status was scoped to the model")
	}
	if IsZcodeEmptyEnvelopeError(nil) || IsZcodeEmptyEnvelopeError(io.EOF) {
		t.Error("a nil error or a plain error was scoped to the model")
	}
}

// The plan gateway silently degrades requests whose app version is stale or
// truncated, so the version the executor sends must be the version the current
// client ships. ZCode 4.2.1 (2026-12-14) dropped the old four-segment desktop
// build scheme for the plain marketing version, so the invariant is now
// "matches the pinned capture and carries at least three segments".
func TestZcodeAppVersionMatchesThePinnedClientBuild(t *testing.T) {
	// zcodeAppVer() honors the ZCODE_IDENTITY_APP_VERSION override; pin the
	// default so an inherited env value cannot break this assertion.
	t.Setenv("ZCODE_IDENTITY_APP_VERSION", "")
	ver := zcodeAppVer()
	if ver != zcodeAppVersion {
		t.Errorf("zcode app version %q does not match the pinned capture %q", ver, zcodeAppVersion)
	}
	if segments := strings.Count(ver, ".") + 1; segments < 3 {
		t.Errorf("zcode app version %q has %d segments, want at least 3 (a truncated version is silently degraded to an empty completion since 2026-11-27)", ver, segments)
	}
}
