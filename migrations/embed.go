// Package migrations embeds the goose migration files so the API and CLI can migrate
// without the SQL files being present on disk.
package migrations

import "embed"

// FS holds every NNNN_name.sql migration in this directory.
//
//go:embed *.sql
var FS embed.FS
