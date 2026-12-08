## Added
- Wiki pages (section `Under the Hood`, so the wiki sidebar keeps its four groups) `wiki/vs-9router.md` ("9RouterX vs 9Router") and
  `wiki/vs-litellm.md` ("9RouterX vs LiteLLM") in the quoted-AI format: a
  plain-language short answer, a feature table, dated sources, and explicit
  "When NOT to use 9RouterX" / "When to use 9RouterX" sections. Each title
  carries the "9RouterX (9Router in Go)" brand string.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_gf2a` exit 0; `vs-9router.html` and
  `vs-litellm.html` render; sitegen icon gate stays green.
- Competitor facts read live 2026-12-08 (LiteLLM README via its raw source;
  9Router repo metadata via gh). No star counts (they move daily).
