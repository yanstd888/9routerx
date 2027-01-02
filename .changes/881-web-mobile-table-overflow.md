### Fixed
- Analytics recent-requests table wrapper is now `overflow-auto` and both
  SecurityPanel table wrappers are `overflow-x-auto`, so on phone widths the
  tables scroll horizontally instead of clipping their right-hand columns
  (In/Out, When, Action) with no way to reach them. The SecurityPanel
  Created column stays hidden below the `md` breakpoint by design.

### Verification
- Class-only change verified against current main; CI covers web build/lint.
