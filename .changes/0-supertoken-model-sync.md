### Fixed
- SuperToken’s Sync Models now adds newly discovered models with their original IDs. Existing labels, limits and models omitted by the connection stay intact. Check Latest Models shows both new and missing IDs before any changes are saved.

### Verification
- The SuperToken regression test and a browser check with a local catalog verified that the first sync added one model and a repeat added zero.
