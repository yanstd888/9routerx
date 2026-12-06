## Fixed
- Token-quota over-admission under concurrency (F-R1). `quotaCheck` read a cached
  spend and admitted on `used < quota`, but two concurrent requests both observed
  the same `used` and were both admitted, so a key could exceed its lifetime token
  quota under concurrency (billing bypass). `reserveQuotaToken` reserves one token
  per admission under a process-local mutex keyed by API key, closing that TOCTOU
  window without adding a ledger write to the hot path. Wired into `quotaCheck`.
## Verification
- Red-first: `TestReserveQuotaToken_*` failed to build before `reserveQuotaToken`
  existed.
- N-concurrent never over-admits past the quota; zero quota admits nothing;
  reservations are per-key (one key's admissions never consume another's).
- `go vet ./...` clean; full `go test ./... -count=1` green.
