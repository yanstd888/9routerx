### Fixed
- ZCode device polling rejects a non-2xx response before decoding it, so a
  gateway error body carrying a `data` payload is no longer reported as a
  pending or ready login.

### Verification
- `TestZcodePollRejectsNon2xxBody`: a 502 with a ready payload returns an error,
  while a 200 pending response still returns no tokens and no error;
  `go test ./internal/handlers/oauth -count=1` and
  `go vet ./internal/handlers/oauth/` pass.
