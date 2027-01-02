### Fixed
- Batch file uploads (`POST /v1/files`, `/files`) between 10MB and 32MB no longer answer 413 from the body-limit middleware: `MediaBodyLimitRules` now carries a `/files` rule at the handler's own 32MiB ceiling (`middleware.MediaMaxFileUploadBytes`, shared by both layers so they cannot drift apart). Uploads above 32MiB are still refused.

### Verification
- `TestBodyLimitRulesCoverMediaUploads/batch_file_upload_matches_handler_cap` and `TestMaxBodyGlobalDoesNotLowerMediaRules` in `internal/middleware`; `internal/handlers/batches` tests pass.
