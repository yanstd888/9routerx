### Fixed
- claude-web no longer uses the raw sessionKey cookie as a connection identifier: when `ConnectionID` is absent it logs and rate-limits by a short sha256-derived id (`key-<8 hex>`), or by the constant `claude-web-anonymous` when there is no key either. Finding 260.

### Verification
- `TestConnectionIDForClaudeWebNeverEchoesKey` and `TestForwardClaudeWebTurnLogHidesKey` (red on `origin/main`, green after the fix).
- `gofmt -l` clean, `go vet ./internal/proxy/executor/` clean, `go test ./internal/proxy/executor/ -count=1` passes.
