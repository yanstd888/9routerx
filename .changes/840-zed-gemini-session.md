## Fixed
- Zed Gemini streams now namespace thought signatures by session, so parallel conversations on one account cannot replay each other's signature.

## Verification
- `TestZedGeminiStreamScopesThoughtSignatureBySession` (fails on origin/main, passes with the fix); `go test ./internal/proxy/executor/ -count=1`; `go vet ./internal/proxy/executor/`.
