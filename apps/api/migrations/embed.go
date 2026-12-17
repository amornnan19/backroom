// Package migrations embeds the goose SQL migrations so tests and tools can
// apply them without reading the file system.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
