## Fixed
- muse-web: seed `__Host-` cookies as host-only (no `Domain`) so Chrome stops discarding the session cookie before it reaches the browser jar.

## Verification
- `TestMusatSeedCookieParams` asserts no `Domain` for `__Host-` names, `Path=/` + `Secure`, the `.muse.ai` domain for ordinary cookies, and `http/cookiejar` host-only scoping.
- `gofmt -l` clean, `go vet ./internal/proxy/executor/` clean, `go test ./internal/proxy/executor/ -count=1` pass.
