package executor

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFreepiHeaderProbeBoundsBuffered426Body feeds a 426 body past the probe's
// cap: the buffer must stop growing while every byte still reaches the client.
func TestFreepiHeaderProbeBoundsBuffered426Body(t *testing.T) {
	rec := httptest.NewRecorder()
	probe := &freepiHeaderProbe{ResponseWriter: rec, buffering: true}
	probe.WriteHeader(http.StatusUpgradeRequired)

	chunk := make([]byte, 32<<10)
	const chunks = 32 // 1 MiB in total, well past the cap
	for i := 0; i < chunks; i++ {
		n, err := probe.Write(chunk)
		if err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		if n != len(chunk) {
			t.Fatalf("write %d reported %d bytes, want %d", i, n, len(chunk))
		}
	}

	if got := len(probe.body); got > freepiMaxProbeBody {
		t.Fatalf("probe buffered %d bytes, want at most %d", got, freepiMaxProbeBody)
	}
	if want := chunks * len(chunk); rec.Body.Len() != want {
		t.Fatalf("client received %d bytes, want all %d", rec.Body.Len(), want)
	}
}
