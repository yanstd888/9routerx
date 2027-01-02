## Fixed
- SubQ Savant capability rows now live in the canonical model table, so a custom OpenAI-compatible node (UUID-keyed provider id) resolves Vision, PDF, Tools, Reasoning and the shared 4M window instead of the generic 4096 text-only fallback. The provider-keyed `subq` block was unreachable from those ids.
- The SuperToken provider points at `https://api.supertoken.id` (model catalogue, chat completions and registry notice) instead of the retired `std.ai.id` host; the dashboard sync test and the free-provider catalogue use the same host.

## Verification
- `go test -count=1 ./internal/providers ./internal/handlers/dashboard`
- `cd web && bun test src`
- `TestGetCapabilitiesForModel_SubqSavantReachableFromCustomNodeID` covers both the `subq` provider id and a custom-node UUID.
