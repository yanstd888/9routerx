---
bump: patch
---
fix(dashboard): persist the round-robin toggle and default providers to round robin sticky 5

- The provider detail read the raw fallbackStrategy key from the parsed
  settings API, so the toggle always rendered off after a reload. It now
  reads connRotateStrategy (the raw key is still accepted) and the sticky
  limit from either shape. Saving folds the parsed entry back to the raw
  shape, so the derived rotateStrategy no longer survives turning the
  toggle off.
- Turning the toggle off writes an explicit fill-first strategy instead of
  deleting the key, which would fall back to the new default.
- Round robin is now the default for every provider, including custom ones,
  with a sticky limit of 5 (was 3, and 1 in the strategy switch).
