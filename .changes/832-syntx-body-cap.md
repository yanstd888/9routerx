### Fixed
- SYNTX executor now returns an explicit upstream error when the stream body exceeds 10MB instead of serving silently truncated output.

### Verification
- `go test ./internal/proxy/executor -count=1` (`TestForwardSyntxRejectsOversizedStream`)
