### Fixed
- Media input caps: a multipart part with no filename and a generic Content-Type is classified by its payload, so audio and video keep their exemption from the 25MB per-item cap.

### Verification
- `go test ./internal/handlers/media -count=1` — `TestMediaInputCap_FilenamelessAudioIsExemptFromItemCap` (red before the fix: 413), `TestMediaInputCap_FilenamelessOpaquePartIsStillCapped`, `TestMediaInputCap_LabelledImageIsNotSniffedAsAudio`.
