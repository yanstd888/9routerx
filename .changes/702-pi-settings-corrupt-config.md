### Fixed
- The pi settings API no longer overwrites a present but unreadable or unparsable `models.json`: the POST answers 500 and leaves the file untouched instead of replacing it with a nearly empty config, and a missing file still reads as no config.

### Verification
- New test `TestPiSettingsPost/a_corrupt_config_is_not_overwritten`: corrupt `models.json` + POST -> 500, file byte-identical.
- `go test ./internal/handlers/media -run 'TestPiSettings' -count=1`
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
