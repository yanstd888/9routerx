## Fixed
- MITM handler missing read deadline (D2-FA-2). `handleConn` did not set
  a `SetReadDeadline` before `http.ReadRequest`/`io.ReadAll` — a peer that
  negotiated SNI then sent an incomplete body held one goroutine+socket
  indefinitely (slow-loris-style connection exhaustion on the 443 listener).
## Verification
- `SetReadDeadline(30s)` before `ReadRequest`, cleared after headers are
  parsed so the handler can take longer to process the body.
- Full MITM test suite green.
