## Fixed
- The Providers dashboard now groups connections once per refresh so large lists load and search faster. The gateway reads vault data with each list and skips unrelated providers on usage pages.

## Verification
- Checked 1,200 active custom providers in Chrome and ran `BenchmarkProviderLists1200` with the vault on and off. Regression tests cover one database read, indexed filtering and a single pass over provider IDs.
