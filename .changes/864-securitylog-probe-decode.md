## Fixed
- Security log probe matching now percent-decodes leniently and repeatedly, so malformed escapes (`%zz`) and double-encoded payloads can no longer evade signature detection.

## Verification
- `go test ./internal/securitylog -count=1` with the new `TestMatchProbeDecodeEvasion` and `TestLenientQueryUnescape` table tests (fail on `origin/main`, pass with the fix).
