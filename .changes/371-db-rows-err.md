# fix(db): row loops now surface iteration errors

`rowserrcheck`/`sqlclosecheck` over `internal/db` found six readers that
returned partially-read data as complete when iteration failed mid-stream
(the active proxy-pool cache, both TopSavers aggregations, the
combo-column probe) and two that skipped `rows.Close` on error paths
(combo-member rename, connection-DEK rewrap). Each reader now runs inside
a closure with `defer rows.Close()` and propagates `rows.Err()`; three
test readers now fail on iteration error instead of asserting on a
partial slice. Happy-path behaviour is unchanged.
