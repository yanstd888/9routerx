### Fixed
- GitLab PAT verification no longer follows redirects: a caller-supplied base that answered the `/api/v4/user` check with a redirect handed the `Private-Token` header to the redirect target (Go does not strip it cross-host) and could complete verification against a host the SSRF gate never judged. The client now refuses redirects with `http.ErrUseLastResponse`, matching the GitLab PKCE token exchange.

### Verification
- `go test ./internal/handlers/oauth/ -run 'TestHandleGitlabPAT' -count=1` (new `TestHandleGitlabPAT_RefusesTokenRedirect` failed before the fix: redirect target dialed with the token, verification succeeded via redirect)
- `go test ./internal/handlers/oauth/ -count=1`
- `go vet ./internal/handlers/oauth/`
