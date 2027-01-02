### Fixed
- Bound the Kiro social token exchange with a dedicated 15s-timeout HTTP client instead of `http.DefaultClient`.

### Verification
- `TestKiroSocialHTTPClientHasTimeout`.
