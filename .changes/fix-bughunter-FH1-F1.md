## Fixed
- Backup restore/delete path traversal (F-1). A `file` parameter holding an
  absolute path or a `..` segment could escape the backup directory, letting a
  caller read an arbitrary `.sqlite` on the host via restore or delete an
  arbitrary file the process user owns via delete. The path is now resolved
  against the backup directory and required to stay within it (containment via
  `hasPrefixDir`); a leading separator is rejected outright. The backup manager
  returns absolute paths, and the delete action legitimately deletes those, so an
  absolute path inside the directory is still accepted.
- `Permissions-Policy` security header (F-H1) added to every response, denying
  camera / microphone / geolocation / payment / usb through this origin.
## Verification
- Red-first: `TestResolveBackupFile_ContainsTraversal` failed before the
  containment — on Windows `/etc/passwd` cleaned into the backup dir and passed
  the prefix check; after the fix a leading separator is rejected outright.
- Existing auto-backup suite green (the delete-by-absolute-path-inside-dir case
  the suite exercises still passes).
- `go vet ./...` clean; full `go test ./... -count=1` green.
