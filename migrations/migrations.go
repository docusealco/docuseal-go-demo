// Package migrations holds the database migrations, embedded so the migrate command needs no files at run time.
package migrations

import "embed"

// FS holds the migration files.
//
//go:embed *.sql
var FS embed.FS
