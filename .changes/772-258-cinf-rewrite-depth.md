# Cap cheaperinference media rewrite depth (PR 772)

## Fixed
- `internal/proxy/executor/cheaperinference_media.go`: `cinfRewriteCarriers`
  now threads a depth and stops past `cinfMaxDepth`, matching
  `cinfDetectMediaKinds`. A deeply nested request body no longer drives
  quadratic re-unmarshal/re-marshal work in the mixed-media normalization walk
  (triage finding 258).

## Verification
- `TestCinfNormalizeMixedMediaStopsAtDepthCap` (5000 nested levels, two media
  kinds) fails on the previous code (`rewrote 2 audio carriers, want only the
  one inside cinfMaxDepth`) and passes now; `gofmt -l` clean, `go vet` clean,
  `go test ./internal/proxy/executor -count=1` ok.
