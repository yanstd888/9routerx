### Fixed
- Webhook target create/update now caps the request body at the handler
  boundary (`middleware.CapBody` + `WriteBodyReadError`), so a mount without
  the route body-limit middleware no longer buffers unbounded bodies and an
  oversized payload is answered 413 naming the limit instead of a generic 400.

### Verification
- `TestDecodeTargetRequestRejectsOversizedBody` (11MB body on a bare mount
  returns 413); `go test ./internal/webhooks/` green.
