### Fixed
- API key authentication no longer trusts a typed-nil (or foreign) value in
  the lookup cache. Such an entry previously counted as a cache hit, skipped
  verification and panicked on `apiKeyObj.IsActive`; it now falls back to the
  database lookup.

### Verification
- Added `TestRequireApiKey_TypedNilCacheEntry`; against the old code it panics
  with a nil pointer dereference, and it passes with the type check.
- `go test ./internal/middleware -count=1` and
  `go vet ./internal/middleware/` pass.
