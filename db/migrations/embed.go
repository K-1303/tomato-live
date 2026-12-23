// Package migrations embeds the SQL files. Add changes as NNN_name.sql; each runs once, in name order.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
