### Added
- `musat-web` now honors `CHROME_PATH`, checks for a system browser and reuses a verified runtime before downloading Google Chrome for Testing Stable on first use. This follows decolua/9router at `1742745`. Both provider gates remain off by default. Set `BROWSER_AUTO_DOWNLOAD=false` to prevent downloads.

### Verification
- Offline Go tests cover lookup order, concurrent installation, failed downloads, executable verification, launch flags and the two provider gates. Live browser and muse.ai checks remain with the owner.
