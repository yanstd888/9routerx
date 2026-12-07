## Fixed
- npm wrapper publish not gated on platform-package success (D9-FA-6).
  A partial platforms failure (one arch 403s, `strategy: fail-fast: false`)
  still published `9routerx@X` with `optionalDependencies` pinning a platform
  package that was never published — a global `npm i -g` that cannot resolve
  its binary on that platform.
## Verification
- Added `if: needs.platforms.result == 'success'` to the wrapper job.
