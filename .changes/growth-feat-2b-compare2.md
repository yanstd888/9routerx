## Added
- Wiki pages `wiki/vs-omniroute.md` ("9RouterX vs OmniRoute") and
  `wiki/vs-openrouter.md` ("9RouterX vs OpenRouter") in the quoted-AI format:
  short answer first, feature table, dated sources, and explicit
  "When NOT to use 9RouterX" / "When to use 9RouterX".
- vs-omniroute states honestly that OmniRoute's catalog is larger and 9RouterX
  is lighter (single binary, no Node.js runtime).
- vs-openrouter frames the real distinction: OpenRouter is a hosted cloud
  service, 9RouterX is self-hosted software you run yourself.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_gf2b` exit 0; both pages render.
- Wiki sidebar stays at four section groups (Pages workflow asserts 4).
- Sitegen icon gate green.
## Anti-fabrication
OmniRoute figures from its repo description via gh on 2026-12-08. OpenRouter
facts from its own docs, read live 2026-12-08. Pricing specifics deliberately
not quoted (they change).
