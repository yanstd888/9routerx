### Normalize Antigravity OAuth email before deriving the connection id

- Trim and lowercase the email once after both identity sources (`id_token` and userinfo), so `User@Example.COM` and `user@example.com` resolve to the same `ag-<hash>` connection instead of inserting a duplicate row.
- Added `TestHandleAntigravityExchange_NormalizesEmailAcrossIdentitySources` covering an id_token exchange followed by a userinfo exchange for the same mixed-case account.
- Verified with `go test ./internal/handlers/oauth -count=1`, `go vet ./internal/handlers/oauth/`, and `gofmt -l`.
