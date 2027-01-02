## Fixed
- The PDF capacity-adapter pool no longer injects nobody: a `*gemini-4*hydrogen*` row claims PDF (hydrogen is the only gemini-4 sibling probed live reading a PDF exactly; carbon/neon/bare `gemini-4` do not claim it) and a `*gemini*helium*` row above the generic `*gemini-4*` row claims Vision+PDF for both `gemini-helium` and the `gemini-4-helium` alias, so a PDF sent to a text combo is routed to helium/hydrogen instead of failing with a 400 from the text head. Helium audio/video stay unclaimed — hydrogen is the probed lane for those.

## Verification
- `TestGeminiHeliumHydrogenPDFCapabilities` pins the table rows, including the `gemini-4-helium` alias and no PDF claim for unprobed `gemini-4`/`-carbon`/`-neon`; the capacity-adapter pool table gains a pdf case pinning helium+hydrogen injection ahead of a text model.
