## Fixed

- Sync bundles no longer carry host-access credentials: `totp`, `tunnelToken`, `tunnelCfApiToken` and `tailscaleAuthKey` are stripped on both export and import, matching the dashboard JSON export, and host-local tunnel/Tailscale runtime state (`tunnelEnabled`, `tunnelUrl`, `tunnelCustomDomain`, `tailscaleEnabled`, `tailscaleUrl`) is never carried in or applied by a bundle. `export-bundle` refuses to write a plaintext bundle when no `ROUTER_MASTER_KEY` is configured instead of warning and writing provider credentials in the clear, and `import-bundle` refuses a plaintext bundle unless the operator explicitly opts in with `9ROUTERX_ALLOW_PLAINTEXT_BUNDLE=1` for a legacy file.

## Verification

- `go test ./internal/syncbundle/ ./cmd/9routerx/` — `TestPlaintextImportRefusedWithoutOptIn`, `TestPlaintextImportAcceptedWithOptIn`, `TestBundleStripsTotpAndHostCredentials` and `TestExportBundleRefusesPlaintext` pass.
