### Fixed

- Netlify relay no longer forwards `content-encoding`, `content-length` or `transfer-encoding` from the upstream response. `fetch` already decompresses the body, so the client was told to gunzip plain text or truncate it at the compressed length; `transfer-encoding` is hop-by-hop.

### Verification

- `go test ./internal/handlers/media -count=1` (`TestNetlifyRelayStripsStaleFramingHeaders` runs the deployed relay source in node against a gzip upstream).
