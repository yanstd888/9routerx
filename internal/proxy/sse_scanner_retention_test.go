// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"strings"
	"testing"
)

// TestScanStreamEvents_MultiLinePayloadSurvivesBufferReuse pins that the lines
// of one event are copied out of the scanner's buffer as they arrive.
//
// bufio.Scanner hands out slices of a buffer it reuses: the next Scan can shift
// the unconsumed tail to the front and overwrite the token it returned before.
// A multi-line event holds the earlier lines until the terminating blank line,
// so a retained alias is joined back corrupted. The first line is sized past
// half of the 64KB scan buffer (scanBufPool) so that shift is guaranteed
// instead of incidental.
func TestScanStreamEvents_MultiLinePayloadSurvivesBufferReuse(t *testing.T) {
	first := strings.Repeat("a", 40*1024)
	second := strings.Repeat("b", 40*1024)
	stream := "data: " + first + "\n" +
		"data: " + second + "\n" +
		"\n"

	var got [][]byte
	err := ScanStreamEvents(strings.NewReader(stream), func(ev SSEEvent) bool {
		got = append(got, append([]byte(nil), ev.Data...))
		return true
	})
	if err != nil {
		t.Fatalf("ScanStreamEvents returned an error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 event, got %d", len(got))
	}
	want := first + "\n" + second
	if string(got[0]) != want {
		at := 0
		for at < len(got[0]) && at < len(want) && got[0][at] == want[at] {
			at++
		}
		t.Fatalf("joined payload diverges at byte %d: got %d bytes, want %d", at, len(got[0]), len(want))
	}
}
