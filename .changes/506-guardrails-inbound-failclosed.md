## Changed

- `internal/guardrails/middleware.go`: `Inbound` no longer forwards a body it cannot scan while a guardrail policy is active for the key. Over-cap bodies (declared or chunked) answer 413, unreadable or non-JSON bodies answer 400, and a policy-store error answers 503. With no policy configured the historical pass-through is unchanged. Guarded keys therefore can no longer use multipart endpoints (`/v1/files`, `/v1/images/edits`, `/v1/audio/transcriptions`) or non-JSON relays.

## Fixed

- `internal/guardrails/chain.go` + `internal/guardrails/resolver.go`: a malformed policy config is logged (`slog.Warn`) when skipped instead of being dropped silently.

## Verification

- `TestInboundOversizedBodyIsRejectedWithPolicy`, `TestInboundOversizedBodyIsForwardedWithoutPolicy`, `TestInboundRejectsNonJSONBodyWithPolicy`, `TestInboundForwardsNonJSONBodyWithoutPolicy`, `TestInboundPolicyLookupErrorFailsClosed`, `TestInboundUnreadableBodyFailsClosed`, `TestMalformedPolicyConfigIsLoggedWhenSkipped` in `internal/guardrails/middleware_test.go`.
- `go vet ./...`, `go test -count=1 ./internal/guardrails ./internal/middleware ./internal/handlers`, `golangci-lint run --new-from-rev=origin/main ./...` -> all pass.
