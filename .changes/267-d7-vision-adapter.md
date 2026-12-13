### Fixed
- The Vision Adapter now shows each pool in fallback order. Use **+N more** to see every model, then move or remove any entry in an enabled pool. The previous count was plain text and left every model after the third out of reach. The row controls follow upstream decolua/9router at `467e8ed`.

### Verification
- The Chromium test in `web/e2e/visionAdapter.test.ts` covers keyboard and mouse expansion, independent pools, and saving changes beyond the three-model preview.
