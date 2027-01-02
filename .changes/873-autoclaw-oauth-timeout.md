### Fixed
- Add a 15s timeout to the Autoclaw OAuth client so a stalled upstream no longer hangs the handler until the browser disconnects.

### Verification
- `TestAutoclawOAuthClientHasTimeout`.
