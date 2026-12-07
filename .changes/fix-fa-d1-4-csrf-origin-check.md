## Fixed
- CSRF defense-in-depth for dashboard POST routes (D1-FA-4). SameSite=Lax
  blocks cross-origin POSTs in modern browsers but is bypassed by sub-domain
  attacks, older browsers, and SameSite=None configurations behind a reverse
  proxy.
## Verification
- Added Origin/Sec-Fetch-Site check for POST/PUT/DELETE/PATCH in
  `RequireDashboardAuth`. A request is safe if: Sec-Fetch-Site is
  same-origin/none, Origin is absent, or Origin matches the request Host.
- Full middleware test suite green.
