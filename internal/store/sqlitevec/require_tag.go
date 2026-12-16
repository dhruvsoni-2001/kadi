//go:build !sqlite_fts5

package sqlitevec

// Keyword search needs FTS5, which the driver leaves out unless the build tag
// is set. This stops the build early instead of failing at run time.
var _ = build_with_tags_sqlite_fts5
