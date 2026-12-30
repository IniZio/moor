// Package migrations holds the SQL files that make the store's tables. The store applies them, and pgtest applies them
// once to the template every test database copies, so the files sit where both can read them.
package migrations

import "embed"

// Files is every migration, goose's format, in the root.
//
//go:embed *.sql
var Files embed.FS
