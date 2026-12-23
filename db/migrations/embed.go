// Package migrations embeds the SQL files so the binary carries its own schema.
// Add the next change as NNN_name.sql (e.g. 002_orders.sql); it runs once, in name order.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
