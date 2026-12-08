## Added
- Changelog-fragment job now carries a GA-4 risk-word gate: scans changed
  public-material files (*.md, *.mdx, *.svelte, *.ts, *.html) for the strongest
  ban-evasion / unlimited phrasings (anti-ban, ban evasion, never hit a limit,
  free forever, no api key needed, cracked api/key) and WARNs for review.
- Negations and mitigating context are filtered out (no claim of / without / not
  / forbidden / do not / guardrail), so the compliance page's own "no claim of
  unlimited" disclaimer does not self-trip.
## Verification
- Mutation-tested: a line with "anti-ban / never hit a limit / free forever"
  fires the warning; the compliance page (which only negates these) does not.
- `python -c "import yaml; yaml.safe_load(...)"` parses.
