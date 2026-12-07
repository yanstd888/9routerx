## Fixed
- codebuddy-intl body transformer missing CLI contract fields (D5-FA-1).
  `transformCodebuddyBody` stripped `stream_options.include_usage`,
  `cache_retention`, and `extra_vars.harnessMetadata` — all required by
  the CLI/2.175.0 captured invariants per OmniRoute codebuddy-intl/body.ts.
  Without these the upstream silently degrades: no token usage tracking,
  no session cache tilt, no multi-turn continuity.
## Verification
- Red-first: `TestTransformCodebuddyBody_CliBodyContract` asserts all three
  fields present after transformation.
- Full executor test suite green.
