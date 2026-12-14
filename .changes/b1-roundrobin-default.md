---
bump: patch
---
fix(routing): restore saved provider settings and default to five requests per account

- The dashboard and gateway default to round robin with a sticky limit of 5.
  Built-in and custom providers inherit the profile strategy and limit
  independently. Saving unrelated profile edits leaves routing choices alone.
- Provider and media detail pages restore account rotation, the sticky limit,
  proxy pool and proxy rotation from raw settings on re-entry. They also
  accept parsed settings. New connections show their assigned proxy pool.
- Turning round robin off saves `fill-first` and clears both sticky keys.
  The saved `fallbackStrategy` takes precedence over stale parsed values.
- Each control patches only its own fields for one provider, preserving
  unrelated edits. Failed saves restore the last confirmed values.
- Connections saves under the provider ID and displays inherited settings
  on re-entry. Account and proxy choices survive a gateway restart.
- Chat and media skip unavailable and excluded accounts before counting a
  turn. A successful chat retry starts the replacement account's window.
  When only one account can serve requests, its five-request windows continue
  as other accounts recover.
- Looking up a custom prefix and recording a successful media response no
  longer spend extra turns in the same account's rotation window.
- Follows the provider and profile precedence in decolua/9router at
  `467e8ed`. 9RouterX uses round robin and 5 in place of upstream's
  `fill-first` and 3 defaults.
