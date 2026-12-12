---
bump: patch
---
fix(proxy): resolve hostname egress proxies through the SSRF allowlist

- A proxy configured by hostname is now exempted from the private-IP guard by
  resolving the name and comparing the dial IP, instead of comparing strings
  that can never match once Go has resolved the name. The answer is cached for
  5 minutes (failures 30 seconds), collapsed by singleflight, and the lookup is
  detached from the caller's context so one aborted request cannot poison every
  proxied dial.
- NewSafeTransport installs http.ProxyFromEnvironment explicitly: a nil Proxy
  field makes net/http ignore the environment, so an ambient egress proxy was
  silently skipped.
- The cached dialer dials an exactly allowlisted proxy name with Go's own
  resolver (both address families, Happy Eyeballs) instead of the
  single-answer DNS cache, which could pin the family the proxy is not
  listening on.
