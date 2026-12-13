---
bump: patch
---
fix(dashboard): persist the round-robin toggle and default providers to round robin sticky 5

- Provider and media detail pages restore connection rotation, the sticky
  limit, proxy pool and proxy rotation on re-entry. They read the stored
  fallbackStrategy and rotateStrategy independently (upstream decolua/9router
  467e8ed) and still accept parsed settings.
- Saving one control updates only its own fields. A stale page can no longer
  erase another provider's settings. Failed edits restore the saved value.
- New connections show their assigned proxy pool when reopened.
- Turning the toggle off writes an explicit fill-first strategy instead of
  deleting the key, which would fall back to the new default.
- Round robin is now the default for every provider, including custom ones,
  with a sticky limit of 5 (was 3, and 1 in the strategy switch).
