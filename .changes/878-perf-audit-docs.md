### Docs: in-process performance audit

- What changed: the benchmark wiki page and `benchmark/RESULTS.md` now carry the
  crosschecked 2027-01-01 in-process audit (ranked table, agreement, fix list);
  current release facts moved to v1.14.0; the 2026-12-16 cross-gateway run is
  labelled historical. README's performance section leads with the audit.
- Why: the published benchmark and wiki pages still described 9RouterX 1.8.4
  and the 2026-12-16 comparison, while the audit measured the current 1.14.0
  build on 2027-01-01.
- Verification: numbers taken from the repeated harness runs and the third
  crosscheck run (agreement within 1-4% on every re-run item); binary size from
  the v1.14.0 release asset metadata; README sponsor section confirmed present.
