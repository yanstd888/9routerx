## Fixed
- Docs-only exemption in the fragment gate was unsound (D9-FA-7). A PR
  that edits only README.md while changing shipped behaviour (wrong env
  var name, wrong knob description) reported "documentation-only" and
  skipped the fragment requirement.
## Verification
- Added README.md to the NOT docs-only arm of the case statement in ci.yml.
- Minimal diff: 3 lines added.
