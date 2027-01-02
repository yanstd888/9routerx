## Added

- Combo cards now render the `memberHealth[]` the API derives: each member pill carries a status dot (ok/cooldown/error/disabled/no-connection/nested/unknown) with recovery time and last error in the tooltip, and members needing attention get a summary line plus a detail row. Stacked on the memberHealth API PR.

## Verification

- `bun test src/components/combos/memberHealth.test.ts` green.
