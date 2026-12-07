## Fixed
- Updater rollback could brick an install (D9-FA-3). `os.Remove(oldPath)`
  fired before the process restarted — if the new binary failed to launch
  (bad libc, missing .pgo asset, corrupt write on power loss), the `.old`
  file was already gone and the install was bricked with no local fallback.
## Verification
- `.old` backup now preserved after the swap. Cleaned up on the next
  successful update cycle.
- Full updater test suite green.
