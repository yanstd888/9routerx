### Fixed

- Cursor agent protobuf `google.protobuf.Value` decoding now reads the fixed64 number payload as IEEE-754 bits (`math.Float64frombits`) instead of an integer bit pattern, so `3.0` no longer decodes to `4613937818241073152`.
- A present-but-empty string value now decodes as `""` instead of `null` (string presence is checked on the field, not on its value).

### Verification

- New regression test `TestCursorAgentValueRoundTripNumberAndEmptyString` round-trips `{"n": 42.5, "s": ""}` and asserts both values survive; it failed before the fix.
- `gofmt -l` clean, `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
