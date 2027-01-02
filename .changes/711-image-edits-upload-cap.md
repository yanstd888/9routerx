## Fixed
- Image edits uploads are now capped at `MediaMaxItemBytes` (25MB) while being read, instead of buffering an uncapped upload into memory before the media guard measured it. Images over the cap are refused with a 400 naming the limit.

## Verification
- `TestHandleImageEdits_ImageOverItemCap` (cap+1 rejected) and `TestFileToDataURI_AtItemCap` (exact cap accepted) in `internal/handlers/media`.
