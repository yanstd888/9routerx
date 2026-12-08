# Growth Runbook — 9RouterX
What to do when a growth-related incident happens. Short, action-first, for the
maintainer (owner) to run. Not a marketing plan.

**Everywhere below, write the name as "9RouterX (9Router in Go)".**

## 1. A fork copies the README wholesale (SERP dilution)
- Confirm it is a verbatim or near-verbatim copy, not a legitimate fork.
- Make sure the canonical sources outrank it: the Pages site is the canonical
  wiki; keep README canonical links intact.
- If the copy misrepresents the project or infringes the name, open a GitHub
  DMCA/takedown on the fork's repository ("Report content" → copyright).
- Do not engage in a public argument. Record the fork URL and date here.

## 2. A harmful fork uses the 9RouterX name
- Check whether it reuses the name or logo in a way that implies we endorse it.
- Report via GitHub: repository → "Report" → choose the applicable reason
  (impersonation / spam / abuse). Attach what it copies.
- If it distributes malware, report it to GitHub Security as well.
- Post a short note in Discussions (Announcements) naming the official repo URL
  only — do not link the harmful fork.

## 3. A release asset is missing or the checksum mismatches
- Re-run the failed `release.yml` run first (`gh run rerun <id> --failed`).
- If an asset is genuinely missing, re-tag is the owner's call — **never
  force-push or rewrite a tag**.
- Point users at the previous good release and `SHA256SUMS.txt` while the fix is
  cut.
- Root-cause before re-cutting: a version.json / VERSION mismatch fails the
  release gate on purpose (see the v1.8.0 manifest incident).

## 4. A public number is questioned ("is 395 real?")
- Answer with the source, not a defense: the number comes from the provider
  registry and is pinned by `TestDocsCountsMatchSource` (see
  `tools/sitegen/counts.json`).
- Show the command: `go run ./tools/sitegen/providercount`.
- If the number is genuinely stale, fix it with
  `go run ./tools/sitegen/providercount -write`, land it, and re-state the
  corrected figure with the date. Do not argue from memory.

## 5. Bus factor of one
The owner holds all deploy credentials, the npm/GHCR publish rights, the
domain, and the release decision. Mitigations already in the repo:
- The wiki + AGENTS.md document the architecture and conventions.
- CONTRIBUTING.md gives contributors the build/test commands.
- This runbook and the compliance pages document the judgement calls.
Keep these current so a new maintainer can take over without a handover call.

## 6. Name confusion (9Router vs 9RouterX)
- Always write "9RouterX (9Router in Go)" in public material.
- State plainly that it is an independent Go evolution, not the original.
- The compliance page and the comparison pages already say this; keep them
  consistent.
- The risk-word lint gate (GA-4) can be extended to check the name form in new
  public material.

## Related
- [Provider Compliance & Risk](https://yanstd888.github.io/9routerx/compliance)
- [docs/reference/FREE_TIERS.md](reference/FREE_TIERS.md)
- `CONTRIBUTING.md`
