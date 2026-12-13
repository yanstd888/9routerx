### Fixed
- Supply chain (security audit, section 9, 4 findings). The privileged release and npm-publish workflows now pin every third-party action to a commit SHA instead of a mutable tag. The installers (`install.sh`, `install.ps1`) verify the downloaded binary against the release's `SHA256SUMS.txt` before installing it. The npm publish only runs for a version that the manifest on main advertises, and verifies the release assets it packages. `cloudflared` is pinned to one release with an embedded SHA-256 per asset (the values match GitHub's published asset digests); an unknown asset or digest is refused instead of downloaded.

### Verification
- Red-first source/behaviour test per finding; `internal/tunnel` and `cmd/9routerx` suites green; `bash -n install.sh` clean.
- No new dependencies. Installer verification trusts the checksum file from the same release origin (it catches corruption or a swapped asset, not a compromised release account).
