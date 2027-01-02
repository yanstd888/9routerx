## Added
- README FAQ documenting the response footer watermark: enabled by default with the community footer text, the lanes it applies to, and how to disable it or change its text in Dashboard → Settings → Response Watermark (#698).

## Verification
- Claims verified against `internal/db/settings.go` (default), `internal/middleware/watermark.go` (default text) and `web/src/components/ProfileSettingsView.svelte` (UI labels). Documentation only.

