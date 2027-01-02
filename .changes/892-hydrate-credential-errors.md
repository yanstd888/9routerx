### Fixed

- Sealed-credential hydrate/read failures are no longer swallowed. A real
  read error from the sealed columns surfaces to the caller (with the
  connection id in the error and the log) instead of degrading to "no sealed
  credentials" and dispatching the lane without its token. Legacy databases
  without the sealed columns and rows with a NULL sealed slot still degrade
  to plaintext, but now log a warning naming the connection. The orphaned
  jailbreak model-config cleanup likewise logs a failed delete instead of
  discarding the error.

### Verification

- `go test -count=1 ./internal/db/` passes, including new
  `TestHydrateSurfacesReadError`, `TestHydrateContextSurfacesReadError` and
  `TestMissingVaultColumnsClassification`.
