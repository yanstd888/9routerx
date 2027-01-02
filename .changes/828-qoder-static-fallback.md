## Fixed
- Qoder: a failed model catalogue refresh no longer hides the static Sonus/Cantus model_config fallback, and the first fetch error is preserved in the returned error.

## Verification
- `go test ./internal/proxy/executor/ -count=1` (TestQoderModelConfig_StaticFallbackSurvivesRefreshFailure, TestQoderModelConfig_RefreshErrorKeepsFirstFetchError)
