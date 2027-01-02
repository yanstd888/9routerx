### Fixed

- Legacy plaintext client API keys no longer stay readable once the
  credential vault is active: startup migration hashes them in place
  (argon2id verifier + lookup index + mask, sentinel in `key`), including
  a mixed row that carries both plaintext and a stale `keyHash` — selection
  is by the `key` column, and verifier/lookup are recomputed from the
  plaintext. The secret value is unchanged, so clients keep
  authenticating; without a vault nothing is rewritten.
- Database export never carries a plaintext API key. A legacy row is
  rewritten to the hash-only shape on the way out — including a mixed row
  that carries both plaintext and a `keyHash`, where the plaintext is
  authoritative and verifier/lookup are recomputed from it — so a restore
  still authenticates the same secret while the export file holds no usable
  credential. The export's excluded-sections list now names plaintext API
  keys.

### Verification

- `go test -count=1 ./internal/app/ ./internal/db/ ./internal/handlers/dashboard/`
  passes, including new `TestHashLegacyApiKeys`,
  `TestHashLegacyApiKeysMixedRow`,
  `TestExportHashesLegacyPlaintextApiKey` and
  `TestExportHashesMixedPlaintextAndKeyHashRow`, and the export/import
  round-trip now asserts the restored row is hash-only.
