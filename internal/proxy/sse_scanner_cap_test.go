// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
)

// cappedStream returns a stream of exactly n bytes: complete `data:` events
// first, then an ignored comment line padding the remainder, so the bytes
// consumed are exact and the event count is known.
func cappedStream(n int) (io.Reader, int) {
	event := []byte("data: x\n\n")
	events := n / len(event)
	rest := n - events*len(event)
	if rest > 0 && rest < 3 {
		events--
		rest += len(event)
	}
	var b bytes.Buffer
	b.Grow(n)
	for i := 0; i < events; i++ {
		b.Write(event)
	}
	if rest > 0 {
		b.WriteString(": ")
		b.Write(bytes.Repeat([]byte("p"), rest-3))
		b.WriteByte('\n')
	}
	return bytes.NewReader(b.Bytes()), events
}

// TestScanEventsStreamCap pins the stream cap's contract: a stream that ends
// at or under MaxUpstreamBodyBytes ends cleanly, one that runs past it is an
// error rather than a silent truncation reported as a finished stream.
func TestScanEventsStreamCap(t *testing.T) {
	scans := map[string]func(io.Reader, func([]byte)) error{
		"ScanStream": func(r io.Reader, onChunk func([]byte)) error {
			return ScanStream(r, onChunk)
		},
		"ScanStreamWithDeadline": func(r io.Reader, onChunk func([]byte)) error {
			return ScanStreamWithDeadline(context.Background(), r, time.Minute, func() bool { return false }, onChunk)
		},
	}
	cases := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"short stream", 1024, false},
		{"exactly at cap", int(constants.MaxUpstreamBodyBytes), false},
		{"one byte over cap", int(constants.MaxUpstreamBodyBytes) + 1, true},
		{"well over cap", int(constants.MaxUpstreamBodyBytes) + 4096, true},
	}
	for scanName, scan := range scans {
		for _, tc := range cases {
			t.Run(scanName+"/"+tc.name, func(t *testing.T) {
				r, wantEvents := cappedStream(tc.size)
				var events int
				err := scan(r, func([]byte) { events++ })
				if tc.wantErr {
					if !errors.Is(err, ErrUpstreamStreamTooLong) {
						t.Fatalf("err = %v, want ErrUpstreamStreamTooLong", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if events != wantEvents {
					t.Fatalf("events = %d, want %d", events, wantEvents)
				}
			})
		}
	}
}

// TestScanEventsStreamCapKeepsNoFinalEvent pins that the truncation is not
// papered over with the last partial event: the tail of an over-cap stream
// never reaches the callback as a complete event.
func TestScanEventsStreamCapKeepsNoFinalEvent(t *testing.T) {
	filler, _ := cappedStream(int(constants.MaxUpstreamBodyBytes) - 2)
	stream := io.MultiReader(filler, strings.NewReader("data: tail\n\n"))

	var sawTail bool
	err := ScanStream(stream, func(payload []byte) {
		if bytes.HasPrefix(payload, []byte("tail")) {
			sawTail = true
		}
	})
	if !errors.Is(err, ErrUpstreamStreamTooLong) {
		t.Fatalf("err = %v, want ErrUpstreamStreamTooLong", err)
	}
	if sawTail {
		t.Fatal("the event past the cap reached the callback")
	}
}
