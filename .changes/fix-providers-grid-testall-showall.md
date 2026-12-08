## Fixed
- The three "Test All" buttons on the providers overview (OAuth / Free Tier /
  API Key) only fired a toast — they probed nothing. Each now actually tests
  every connection in that category's providers, one at a time (so a metered
  upstream is not burst), and reports a pass/fail tally. Buttons disable while a
  category test is running.
- Only the API-key category had a "Show all" expander; OAuth and Free Tier
  rendered their full lists with no expander, and none of them were confusable
  with the adjacent "Test All" tile. Added the same "Show all N providers"
  expander to OAuth and Free Tier so every category expands the same way.
## Verification
- `bun run build` exit 0; `bun run ratchet:svelte` 0 new errors (baseline 63).
- The expander wiring is component-local `$state` read by the grid's derived
  list (same pattern as the existing API-key expander).
