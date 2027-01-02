## Fixed
- Strip the full balanced tool-call JSON object from visible reply content in the web-cookie tool bridge (`balancedBraceRe` only matched the `{"name":` prefix, so the object was never removed).

## Verification
- `TestParseWebCookieToolCallReplyStripsRawBraceCall` fails on the previous code and passes with the fix; `go test ./internal/proxy/executor/ -count=1` and `go vet ./internal/proxy/executor/` pass.
