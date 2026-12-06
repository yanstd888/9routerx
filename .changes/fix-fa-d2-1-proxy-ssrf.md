## Fixed
- SSRF via proxy-test handler (D2-FA-1). `HandleProxyTest` accepted an arbitrary
  `testURL` from the dashboard user and dialed it through the configured proxy
  without any SSRF guard. The `NewSafeTransportForProxy` guard only protects the
  proxy endpoint dial, not the testURL destination. Added
  `proxy.AssertDispatchURLAllowed(testURL, false)` before constructing the HTTP
  client — same netguard predicate as the main dispatch path.
## Verification
- Red-first: `TestHandleProxyTest_RejectsPrivateURLs` asserts 403 for 8
  private/reserved URLs (cloud metadata, RFC1918, loopback, CGNAT, link-local)
  and non-403 for a public URL.
- Full dashboard test suite green.
