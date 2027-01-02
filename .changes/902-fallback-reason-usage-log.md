## Added

- Usage history rows now name who actually served: the meta JSON always carries provider, model, connection and `servedMember`, plus the combo and a `fallbackReason` (`provider/model=status;...`) when earlier combo members failed, so a tail-served row can no longer masquerade as the combo head. `fallbackReason` is combo-only; `"none"` is written when combo dispatch installed the attempt recorder and no earlier member failed (usage is logged inside the forward, before the serving attempt is recorded, so an empty recorder on a serving row means the head served) — a combo row with no recorder at all omits the field rather than guessing. A successful attempt recorded with status 0 and no error counts as 200, so the serving member is never reported as `provider/model=0`. The structured usage log line gains `combo`, `served_member` and `fallback_reason` keys on the same terms.

## Verification

- `go test -count=1 ./internal/handlers/chat/` green (`TestUsageMetaJSONFallbackReason`, `TestUsageMetaJSONFallbackReasonNoneForComboHead`, `TestUsageMetaJSONFallbackReasonComboOnlyAndEvidenceBased`, and `TestComboDispatchFallbackReasonThroughRealPath` driving the actual combo dispatch: head-serves records `"none"`, head-503 records only `openai/gpt-4o=503`); `go vet` clean.
