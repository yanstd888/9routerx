package chat

import (
	"bytes"
	"testing"

	"github.com/yanstd888/9routerx/internal/constants"
)

// TestReadUpstreamBodyOverflowIsError: a body past the cap must error
// explicitly, never come back silently truncated.
func TestReadUpstreamBodyOverflowIsError(t *testing.T) {
	over := bytes.Repeat([]byte("x"), int(constants.MaxUpstreamBodyBytes)+1)
	if _, err := readUpstreamBody(bytes.NewReader(over)); err == nil {
		t.Fatal("body cap+1: want error, got nil")
	}
	atCap := bytes.Repeat([]byte("x"), int(constants.MaxUpstreamBodyBytes))
	body, err := readUpstreamBody(bytes.NewReader(atCap))
	if err != nil {
		t.Fatalf("body at cap: %v", err)
	}
	if int64(len(body)) != constants.MaxUpstreamBodyBytes {
		t.Fatalf("body at cap: len = %d", len(body))
	}
}
