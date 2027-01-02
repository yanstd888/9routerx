## Fixed

- Gemini-native streaming responses now end with the OpenAI `[DONE]` terminal: the lane had no terminal frame of its own and dropped an upstream one, so clients reading until `[DONE]` hung until the connection closed.

## Verification

- `go test ./internal/proxy/executor/ -run TestGeminiStream -count=1` (`TestGeminiStream_EndsWithDone`, fails on origin/main, passes with the fix)
- `go vet ./internal/proxy/executor/`, `gofmt -l` clean
