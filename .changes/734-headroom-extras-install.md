### Fixed

- Headroom compression extras can be installed on a fresh machine: `InstallHeadroomExtras` no longer requires the `headroom` CLI to already exist, since the `pip install headroom-ai[proxy,...]` it runs is what installs it. Python >= 3.10 remains the only prerequisite.

### Verification

- `go test ./internal/headroom -count=1` (includes `TestInstallHeadroomExtrasWithoutBinary`: no headroom binary + Python present -> pip install runs)
- `go vet ./internal/headroom/`
