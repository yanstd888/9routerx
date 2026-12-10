---
bump: patch
---

feat(proxypool): auto-scan and prune dead proxy pools (default dry-run)

The second half of the harvester: a scan pass probes every pool's URLs and
decides what to do with pools that are entirely dead.

- ScanCycle is dependency-injected (lister/deleter/bindings/prober), so it is
  tested offline.
- Bound-protection reuses the same rule the delete handler enforces: a pool a
  live connection depends on is never auto-deleted, only reported as skipped.
- Dry-run by default: it reports what it would delete until the operator opts
  into real deletion.
- A pool is dead only when every one of its URLs fails the probe; one alive
  URL keeps it.

Stacked on the harvester PR (shares the same package and prober interface).
