## Fixed
- Combo optimistic lock (A11/F-R2) is now a true compare-and-swap. The advisory
  read-then-write could be raced: two concurrent editors both passed the version
  check and both wrote, the last silently overwriting the first. `UpdateComboIfVersion`
  now guards the UPDATE with `AND updatedAt = ?` and reports `RowsAffected == 0` when
  the version moved, which the handler surfaces as 409. The strategy write is folded
  into the guarded statement so a losing editor cannot drop a combo's strategy.
- The combo version token now uses nanosecond precision (RFC3339Nano). Second-precision
  tokens let two edits in the same second produce an identical version, defeating the
  CAS (caught by the new test).
- Default behaviour unchanged: an edit that does not opt into optimistic locking
  (absent `updatedAt`) still saves directly.
## Verification
- Red-first: `TestUpdateComboIfVersion_CAS` failed before the fix — a stale version
  reported `RowsAffected = 1` because second-precision tokens collided. Green after
  the nanosecond fix.
- `TestUpdateComboIfVersion_AbsentVersionIsOff` pins the A11 default-OFF contract
  (absent version saves directly).
- Existing combos suite green unchanged.
