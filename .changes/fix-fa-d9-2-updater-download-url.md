## Fixed
- SSRF-by-manifest in the updater (D9-FA-2). The download URL inside the
  manifest body was used verbatim with no scheme validation — a poisoned
  manifest could make the updater GET any URL (internal metadata, internal
  admin panels) and then attempt to write the response over the running binary.
## Verification
- Added HTTPS scheme validation with loopback exception (for tests using
  httptest.NewServer).
- Full updater test suite green.
