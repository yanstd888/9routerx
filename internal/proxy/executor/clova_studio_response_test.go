package executor

import (
	"runtime"
	"strings"
	"testing"
)

// TestClovaConvertFramesGrowLinearly pins the converted output to linear
// allocation: repeated immutable concatenation of result.frames would copy the
// whole accumulated output for every frame, so TotalAlloc grows quadratically
// with the frame count.
func TestClovaConvertFramesGrowLinearly(t *testing.T) {
	const frames = 4000
	var raw strings.Builder
	for i := 0; i < frames; i++ {
		raw.WriteString("data: {\"message\":{\"content\":\"x\"}}\n\n")
	}
	input := []byte(raw.String())

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result := clovaConvert(input, "id", "model", 0)
	runtime.ReadMemStats(&after)

	if result.chunks != frames {
		t.Fatalf("converted %d chunks, want %d", result.chunks, frames)
	}
	const budget = 64 << 20
	if got := after.TotalAlloc - before.TotalAlloc; got > budget {
		t.Fatalf("clovaConvert allocated %d bytes for %d frames, want under %d (quadratic concatenation)", got, frames, budget)
	}
}
