// 9RouterX — stream truncation must surface as an error, not success.
package executor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// errAfterReader yields its payload once, then fails like an upstream
// connection reset mid-stream.
type errAfterReader struct {
	payload []byte
	done    bool
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, errors.New("connection reset by peer")
	}
	r.done = true
	return copy(p, r.payload), nil
}

var _ io.Reader = (*errAfterReader)(nil)

func assertNoTerminator(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, `"finish_reason":"stop"`) || strings.Contains(body, `"finish_reason": "stop"`) {
		t.Errorf("truncated stream must not carry a finish_reason stop chunk, body: %s", body)
	}
	if strings.Contains(body, "[DONE]") {
		t.Errorf("truncated stream must not carry [DONE], body: %s", body)
	}
}

func TestStreamChatGPTWebTruncatedUpstreamErrors(t *testing.T) {
	event := "data: {\"message\":{\"content\":{\"parts\":[\"hello\"]}}}\n\n"
	for _, isStream := range []bool{true, false} {
		rec := httptest.NewRecorder()
		err := streamChatGPTWebResponse(rec, &errAfterReader{payload: []byte(event)}, "m", isStream)
		if err == nil {
			t.Errorf("isStream=%v: truncated upstream must return an error", isStream)
		}
		assertNoTerminator(t, rec.Body.String())
	}
}

func TestStreamBaiduMuseTruncatedUpstreamErrors(t *testing.T) {
	event := "data: {\"result\":\"hello\"}\n\n"
	for _, isStream := range []bool{true, false} {
		rec := httptest.NewRecorder()
		err := streamBaiduMuseResponse(rec, &errAfterReader{payload: []byte(event)}, "m", isStream)
		if err == nil {
			t.Errorf("isStream=%v: truncated upstream must return an error", isStream)
		}
		assertNoTerminator(t, rec.Body.String())
	}
}

func TestStreamVeniceFreeTruncatedUpstreamErrors(t *testing.T) {
	event := "{\"kind\":\"content\",\"content\":\"hello\"}\n"
	for _, isStream := range []bool{true, false} {
		rec := httptest.NewRecorder()
		err := streamVeniceFreeResponse(rec, &errAfterReader{payload: []byte(event)}, "m", isStream)
		if err == nil {
			t.Errorf("isStream=%v: truncated upstream must return an error", isStream)
		}
		body := rec.Body.String()
		if strings.Contains(body, `"finish_reason":"stop"`) {
			t.Errorf("isStream=%v: truncated stream must not carry a finish_reason stop chunk, body: %s", isStream, body)
		}
		if !isStream {
			if body != "" {
				t.Errorf("non-streaming failure wrote a body: %s", body)
			}
			continue
		}
		// HTTP 200 is already committed, so the client only learns of the
		// truncation from the in-band error frame (which closes with [DONE]).
		if !strings.Contains(body, `"error"`) || !strings.Contains(body, "data: [DONE]") {
			t.Errorf("streaming truncation must close with an in-band error frame, body: %s", body)
		}
	}
}

func TestStreamVeniceFreeImmediateReadErrorEmitsInbandError(t *testing.T) {
	rec := httptest.NewRecorder()
	err := streamVeniceFreeResponse(rec, iotest.ErrReader(errors.New("connection reset by peer")), "m", true)
	if err == nil {
		t.Fatal("immediate upstream read error must return an error")
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"error"`) {
		t.Errorf("client must see an in-band error frame, body: %s", body)
	}
	if strings.Contains(body, `"finish_reason":"stop"`) {
		t.Errorf("failed turn must not carry a success terminal, body: %s", body)
	}
}

func TestStreamGptmeTruncatedUpstreamErrors(t *testing.T) {
	event := "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	for _, isStream := range []bool{true, false} {
		rec := httptest.NewRecorder()
		err := streamGptmeResponse(rec, &errAfterReader{payload: []byte(event)}, "m", isStream, 0)
		if err == nil {
			t.Errorf("isStream=%v: truncated upstream must return an error", isStream)
		}
		assertNoTerminator(t, rec.Body.String())
	}
}

func TestConolPollTruncatedUpstreamErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := "{\"type\":\"assistant\",\"content\":\"hello\"}\n"
		// Promise far more than is sent, then close: the client scanner
		// sees an unexpected EOF mid-stream.
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+10000))
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	if _, err := conolPoll(context.Background(), srv.Client(), srv.URL, "cookie", "sess"); err == nil {
		t.Error("truncated conol stream must return an error, not the partial text")
	}
}

func TestCommandcodeStreamLargeEventLine(t *testing.T) {
	big := strings.Repeat("x", 300*1024)
	upstream := "{\"type\":\"text-delta\",\"text\":\"" + big + "TAILMARKER\"}\n"
	rec := httptest.NewRecorder()
	req := &Request{Ctx: context.Background()}
	if err := handleCommandcodeStream(rec, req, strings.NewReader(upstream), "m"); err != nil {
		t.Fatalf("handleCommandcodeStream: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "TAILMARKER") {
		t.Error("300KB event line must reach the client, not be dropped by the scanner buffer")
	}
}

func TestCommandcodeStreamTruncatedUpstreamErrors(t *testing.T) {
	event := "{\"type\":\"text-delta\",\"text\":\"hello\"}\n"
	rec := httptest.NewRecorder()
	req := &Request{Ctx: context.Background()}
	err := handleCommandcodeStream(rec, req, &errAfterReader{payload: []byte(event)}, "m")
	if err == nil {
		t.Error("truncated upstream must return an error")
	}
	assertNoTerminator(t, rec.Body.String())
}
