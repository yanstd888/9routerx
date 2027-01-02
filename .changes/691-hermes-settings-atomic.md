### Fixed
- Hermes settings writes (config.yaml and .env) are atomic: a 0600 temp file is synced and renamed over the target, so a crash or failed write cannot truncate the existing file, and a chmod failure can no longer report an error after the content was committed.

### Verification
- `go test ./internal/handlers/media -count=1`
- New tests cover a read-only directory keeping the old config and a short write keeping the old .env with no temp file left behind.
