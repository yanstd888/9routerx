## Fixed
- Fallback asset picker could pick a wrong-platform binary (D9-FA-4).
  When no OS+arch match existed, the updater took the first non-checksum
  asset, which could be a different platform's binary (150 MB download,
  wasted install cycle).
## Verification
- Fallback picker now prefers an asset containing the current
  `runtime.GOOS` and `runtime.GOARCH`. Only uses the first non-checksum
  asset as a last resort.
- Full updater test suite green.
