## Fixed
- GigaChat token exchange no longer holds the global cache mutex across the network request, so concurrent requests for different credentials are no longer serialized behind each other.

## Verification
- `go test ./internal/proxy/executor/ -run TestGigachatAccessDoesNotSerializeDifferentKeys -count=1`
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
