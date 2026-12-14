// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/handlerutil"
)

// TestHandleTestModelRefusesOversizedBody pins the cap on the Test button's
// body: past 1 MB it is not a probe and must not be read into memory.
func TestHandleTestModelRefusesOversizedBody(t *testing.T) {
	h := &MediaHandler{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/models/test", strings.NewReader(strings.Repeat(" ", probeRequestLimit+1)))
	h.HandleTestModel(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body was %d bytes)", rec.Code, probeRequestLimit+1)
	}
}

// TestHasVideoJobRejectsFailedStatus pins that a job reporting its own failure
// is not a live job: any status string used to count as alive.
func TestHasVideoJobRejectsFailedStatus(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"id":"job-1","status":"failed"}`, false},
		{`{"status":"error"}`, false},
		{`{"status":"cancelled"}`, false},
		{`{"id":"job-2","status":"queued"}`, true},
		{`{"id":"job-3"}`, true},
		{`{"video_url":"https://x/v.mp4"}`, true},
	}
	for _, c := range cases {
		if got := parseProbeBody([]byte(c.body)).hasVideoJob(); got != c.want {
			t.Errorf("hasVideoJob(%s) = %v, want %v", c.body, got, c.want)
		}
	}
}

func TestProbeContextFlag(t *testing.T) {
	bg := context.Background()
	if handlerutil.IsProbeContext(bg) {
		t.Error("expected background context to not be probe context")
	}

	probeCtx := handlerutil.WithProbeContext(bg)
	if !handlerutil.IsProbeContext(probeCtx) {
		t.Error("expected probe context to report true")
	}
}

// TestIsProbeKindAcceptsCatalogKinds pins the vocabulary the dashboard sends.
// ModelItem.kind comes from getModelKind, whose fallback is "llm" (and some
// rows say "chat"), so those two must map onto the chat probe instead of being
// refused with 400 "unsupported model kind".
func TestIsProbeKindAcceptsCatalogKinds(t *testing.T) {
	for _, kind := range []string{"", "llm", "chat", "embedding", "image", "tts", "stt", "video", "systemone"} {
		if !isProbeKind(kind) {
			t.Errorf("isProbeKind(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{"webSearch", "webFetch", "nope"} {
		if isProbeKind(kind) {
			t.Errorf("isProbeKind(%q) = true, want false", kind)
		}
	}
}

func TestParseProbeBody_UnwrapsSingleObjectEnvelope(t *testing.T) {
	parsed := parseProbeBody([]byte(`{"data":{"choices":[{"message":{"content":"hi"}}]}}`))
	if _, ok := parsed.object["choices"]; !ok {
		t.Fatalf("generic envelope was not unwrapped: %v", parsed.object)
	}
	if _, ok := parsed.object["data"]; ok {
		t.Error("outer envelope field still present after unwrap")
	}
}

func TestParseProbeBody_LeavesMultiFieldObjectAlone(t *testing.T) {
	parsed := parseProbeBody([]byte(`{"data":{"choices":[]},"meta":{"ok":true}}`))
	if _, ok := parsed.object["data"]; !ok {
		t.Error("ambiguous envelope must not be unwrapped")
	}
}

func TestReadProbeResult_BlockedCooldownResponse(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusBadGateway)
	rec.Write([]byte(`{"error":{"message":"no available connections for provider: deepseek (all in cooldown, earliest reset 2026-10-09T01:00:00Z)","code":502}}`))

	res := readProbeResult(rec, "")
	if res.OK {
		t.Error("expected OK to be false for 502")
	}
	if !res.Blocked {
		t.Error("expected Blocked to be true for all in cooldown")
	}
	if res.ResetAt != "2026-10-09T01:00:00Z" {
		t.Errorf("ResetAt = %q, want 2026-10-09T01:00:00Z", res.ResetAt)
	}
}

func TestReadProbeResult_StandardErrorIsNotBlocked(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusInternalServerError)
	rec.Write([]byte(`{"error":{"message":"upstream error: internal failure"}}`))

	res := readProbeResult(rec, "")
	if res.OK {
		t.Error("expected OK to be false")
	}
	if res.Blocked {
		t.Error("expected Blocked to be false for standard 500 error")
	}
	if res.ResetAt != "" {
		t.Errorf("expected empty ResetAt, got: %q", res.ResetAt)
	}
}

func TestReadProbeResult_MidStreamTimeoutInconclusive(t *testing.T) {
	// 1. SSE stream emitting valid first token then status 499/504 -> ok = true with inconclusive note
	rec1 := httptest.NewRecorder()
	rec1.WriteHeader(499)
	rec1.Write([]byte(`data: {"choices":[{"delta":{"content":"hello"}}]} `))

	res1 := readProbeResult(rec1, "")
	if !res1.OK {
		t.Errorf("expected OK=true for stream with first token, got OK=false, error=%q", res1.Error)
	}
	if res1.Note != "inconclusive (first token received)" {
		t.Errorf("Note = %q, want %q", res1.Note, "inconclusive (first token received)")
	}

	// 2. Probe that never receives an answer within the window -> inconclusive:
	// ok = true with a note, not a hard error the UI would paint red.
	rec2 := httptest.NewRecorder()
	rec2.WriteHeader(499)
	rec2.Write([]byte(``))

	res2 := readProbeResult(rec2, "")
	if !res2.OK {
		t.Errorf("expected OK=true for an inconclusive empty aborted probe, got OK=false, error=%q", res2.Error)
	}
	if res2.Note != "inconclusive (no response body)" {
		t.Errorf("expected an inconclusive note for an empty aborted probe, got %q", res2.Note)
	}
	if res2.Error != "" {
		t.Errorf("expected no hard error for an inconclusive probe, got %q", res2.Error)
	}
	if !res2.Skipped {
		t.Error("an inconclusive probe must be reported as skipped, not passed")
	}
}

func TestReadProbeResult_ReviewerFindingsAndRequirements(t *testing.T) {
	t.Run("200 error envelope containing metadata-colon foo returns ok false with real error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		rec.Write([]byte(`{"error":{"message":"invalid metadata-colon foo"}}`))

		res := readProbeResult(rec, "")
		if res.OK {
			t.Error("expected OK to be false for 200 error envelope")
		}
		if res.Error == "" {
			t.Error("expected non-empty error for 200 error envelope")
		}
		if res.Note != "" {
			t.Errorf("expected empty note, got %q", res.Note)
		}
	})

	t.Run("200 stream with only DONE returns ok false", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		rec.Write([]byte(`data: [DONE]`))

		res := readProbeResult(rec, "")
		if res.OK {
			t.Error("expected OK to be false for stream with only [DONE]")
		}
		if res.Note != "" {
			t.Errorf("expected empty note, got %q", res.Note)
		}
	})

	t.Run("503, 429 and 401 with empty bodies keep err HTTP status", func(t *testing.T) {
		for _, code := range []int{503, 429, 401} {
			rec := httptest.NewRecorder()
			rec.WriteHeader(code)
			rec.Write([]byte(``))

			res := readProbeResult(rec, "")
			if res.OK {
				t.Errorf("code %d: expected OK to be false", code)
			}
			if !strings.Contains(res.Error, "HTTP ") {
				t.Errorf("code %d: expected error to keep HTTP status text, got %q", code, res.Error)
			}
		}
	})

	t.Run("mid-stream timeout stays inconclusive (ok true, note set)", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(499)
		rec.Write([]byte(``))

		res := readProbeResult(rec, "")
		if !res.OK {
			t.Error("expected OK to be true for an inconclusive probe")
		}
		if res.Note == "" {
			t.Error("expected a non-empty inconclusive note")
		}
	})

	t.Run("completed healthy 200 stays ok true and never labelled inconclusive", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		rec.Write([]byte(`{"choices":[{"message":{"content":"hello"}}]}`))

		res := readProbeResult(rec, "")
		if !res.OK {
			t.Errorf("expected OK=true for healthy 200, got error=%q", res.Error)
		}
		if res.Note != "" {
			t.Errorf("expected empty note for healthy 200, got %q", res.Note)
		}
	})
}
