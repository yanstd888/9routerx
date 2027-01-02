### Fixed

- `internal/handlers/usage_export.go`: the usage export no longer swallows streaming errors after its 200 and attachment headers are committed. `streamRows` returns the error that stopped it (a failed page read or emit), the CSV export appends an explicit abort comment, and the JSON export is an envelope carrying `row_count`, `truncated` and `error`, so a truncated or aborted export is no longer indistinguishable from a complete short file. The underlying error is logged; the downloaded file only carries a generic message.

### Verification

- `TestStreamRows_ReturnsPageError` fails the ledger read mid-export and asserts the error is returned with the rows already written, not a silent short export.
- `TestHandleUsageExport_ReportsLedgerError` asserts the CSV abort marker and the JSON `error` field after a ledger failure.
- `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/handlers` and `go vet ./internal/handlers` pass.
