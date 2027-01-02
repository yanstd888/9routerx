### Fixed

- `internal/handlers/media/media_caps_json.go`: `measureJSONInput` refreshes the member name when a JSON container opens at a depth an earlier sibling already used, so base64 under `notes` is no longer charged to `images` (or the reverse) and each value is measured against its own key.

### Verification

- `TestMediaInputCap_ChargesSiblingKeysToTheirOwnMember` (`internal/handlers/media/media_cap_verify_gaps_test.go`): both sibling orders measure exactly one media item.
- `go test ./internal/handlers/media -count=1`, `go vet ./internal/handlers/media/`, `gofmt -l` -> all clean.
