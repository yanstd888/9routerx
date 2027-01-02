package executor

import (
	"fmt"
	"io"

	"github.com/yanstd888/9routerx/internal/constants"
)

// cappedStream bounds how many bytes one upstream response stream may deliver
// to a scanner lane (EX-02). The per-line scanner cap alone lets a peer that
// keeps sending lines grow memory without bound; the total cap matches the
// upstream body ceiling the non-streaming paths already enforce.
func cappedStream(r io.Reader) io.Reader {
	return io.LimitReader(r, constants.MaxUpstreamBodyBytes)
}

// readUpstreamBodyCapped reads a whole non-stream upstream body with the
// shared cap. Reading cap+1 makes overflow an explicit error instead of
// silently forwarding a truncated body as if it were whole; a body exactly
// at the cap is still accepted.
func readUpstreamBodyCapped(r io.Reader) ([]byte, error) {
	return readUpstreamBodyCappedAfter(nil, r)
}

// readUpstreamBodyCappedAfter is readUpstreamBodyCapped for a body whose
// head was already sniffed off the reader: the head counts toward the cap,
// and the returned body is head+rest.
func readUpstreamBodyCappedAfter(head []byte, r io.Reader) ([]byte, error) {
	rest, err := io.ReadAll(io.LimitReader(r, constants.MaxUpstreamBodyBytes-int64(len(head))+1))
	if err != nil {
		return nil, err
	}
	if int64(len(head)+len(rest)) > constants.MaxUpstreamBodyBytes {
		return nil, fmt.Errorf("upstream response body exceeds %d bytes", constants.MaxUpstreamBodyBytes)
	}
	return append(head, rest...), nil
}
