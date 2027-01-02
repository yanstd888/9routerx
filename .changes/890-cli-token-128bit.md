## Changed

- The local CLI token (`x-9r-cli-token`) is now 32 hex chars (128-bit) instead of 16 (64-bit). The daemon derives it through the same `CLIToken` helper, so the longer form is self-consistent; an external client still deriving the legacy 16-char form is accepted only with the explicit `9ROUTERX_CLI_TOKEN_LEGACY=1` opt-in, since accepting it keeps the effective strength at 64-bit.

## Verification

- `go test ./internal/auth/` — `TestCLITokenLength128Bit` (new) and the existing CLI token round-trip tests pass.
