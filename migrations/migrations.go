// Package migrations holds the SQL schema history (ADR 0015). Files are named
// NNNN_description.sql; once merged to main a file is never edited, only
// followed by a new one.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
