# Release Notes Template

Template for the next release. Replace every `<...>` placeholder, delete the
sections that are empty, and keep the order. Two sentences of summary first,
then highlights, then how to use it, then fixes, then upgrade notes, then how
to verify the download.

Semver discipline: a new user-facing **feature** is MINOR, a breaking change is
MAJOR, everything else is PATCH. If a patch release would carry a feature, it is
the wrong release.

## Structure

```markdown
# 9RouterX v<MAJOR.MINOR.PATCH>

<One or two sentences: what changed and who it matters to. No task IDs here.>

## Highlights
- **<Name>** — <what it does, in plain language>. <Why you'd care.>
- ...

## How to use it
<Copy-paste config or command for the headline feature.>

## Fixed
- <What was broken, now not.>

## Upgrade / breaking
- <Any knob renamed, default flipped, or migration needed. Delete if none.>

## Verify your download
Download the binary for your platform from the release page and check it
against `SHA256SUMS.txt`:

    sha256sum -c <(grep <your-asset-name> SHA256SUMS.txt)

All five binary assets (linux-amd64/arm64, darwin-amd64/arm64,
windows-amd64) ship with the release and are listed in `SHA256SUMS.txt`.
```

## Rules

- **No task IDs** (`W-1`, `T-4`, `GO-n`, `FA-...`) and no long internal test
  names in the notes. Those live in `CHANGELOG.md` and the commit log.
- **Write for the user**, not for the team: say what changed and why, not how
  the work was split up.
- **Default-OFF** features say so, so an unconfigured install knows nothing
  moved.
- **Assets**: `SHA256SUMS.txt` ships with every release (verified in
  `release.yml`). SBOM/provenance is not produced yet — when an attestation
  task lands it will be listed here too.

## Example (next release)

```markdown
# 9RouterX v1.9.0

A free-tier reference page, a provider compliance guide, and a counts gate that
stops the README from drifting from the code. Installers unchanged.

## Highlights
- **Free-tier reference** — one page listing per-provider free quotas, reset
  windows and the source for each number, instead of scattered claims.
- **Provider compliance guide** — states plainly which lane reaches a provider
  (official API, published free tier, or browser session) and what each puts
  on you.
- **Counts gate** — CI now fails if a README number stops matching the provider
  registry, so figures cannot silently drift.

## Fixed
- Landing page provider count now matches the README (both derive from the
  registry).

## Verify your download
    sha256sum -c <(grep 9routerx-linux-amd64 SHA256SUMS.txt)
```
