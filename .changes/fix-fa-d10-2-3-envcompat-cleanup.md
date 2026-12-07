## Fixed
- Package docstring claimed legacy prefix was `9ROUTERX_* / 9ROUTER_*` but
  every actual legacy name is `NINEROUTER_*` (D10-FA-3).
- Updated `IsDeprecatedSet` docstring to note it is exported for the
  startup doctor check (D10-FA-2).
## Verification
- grep confirms all actual legacy names are `NINEROUTER_*`.
- `IsDeprecatedSet` is exported API — retained with updated docstring.
