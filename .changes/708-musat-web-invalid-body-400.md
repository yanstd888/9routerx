### Fixed
- `internal/handlers/media/musat_web.go`: the muse.ai image and video lanes
  answer a malformed JSON body or a missing prompt with 400 instead of
  returning the error to the dispatch fallback, which reported it as 502.

### Verification
- `go test ./internal/handlers/media -count=1` (`TestMusatWeb_InvalidBody_400`)
  and `go vet ./internal/handlers/media/`.
