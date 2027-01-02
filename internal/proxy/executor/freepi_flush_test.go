package executor

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFreepiHeaderProbeForwardsFlush pins the streaming contract: the probe
// must stay an http.Flusher so the heartbeat writer can flush through it, but
// a buffered 426 is never flushed to the client early.
func TestFreepiHeaderProbeForwardsFlush(t *testing.T) {
	rec := httptest.NewRecorder()
	probe := &freepiHeaderProbe{ResponseWriter: rec, buffering: true}
	f, ok := any(probe).(http.Flusher)
	if !ok {
		t.Fatal("freepiHeaderProbe does not implement http.Flusher")
	}

	probe.WriteHeader(http.StatusUpgradeRequired)
	f.Flush()
	if rec.Flushed {
		t.Fatal("flush reached the client while the 426 body was still buffered")
	}

	retry := &freepiHeaderProbe{ResponseWriter: rec, buffering: true}
	retry.WriteHeader(http.StatusOK)
	rf, ok := any(retry).(http.Flusher)
	if !ok {
		t.Fatal("freepiHeaderProbe does not implement http.Flusher")
	}
	rf.Flush()
	if !rec.Flushed {
		t.Fatal("flush did not reach the client after buffering ended")
	}
}
