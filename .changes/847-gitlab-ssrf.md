## Fixed
- GitLab OAuth token refresh no longer sends the refresh token and client secret to a connection-supplied instance URL that points at loopback, a private network, or a cloud metadata endpoint. The refresher now applies the same SSRF policy as the GitLab login and PAT paths: metadata endpoints are always refused, and private targets are allowed only with `ALLOW_PRIVATE_NETWORKING`.

## Verification
- `go test ./internal/proxy/oauth/ -count=1` (`TestGitlabRefreshRefusesInternalInstanceURL`, `TestGitlabRefreshRefusesMetadataInstanceURL`)
- `go vet ./internal/proxy/oauth/`
