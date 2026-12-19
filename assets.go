// Package paysplit holds the files that ship inside the program: HTML templates and static files.
package paysplit

import "embed"

//go:embed web/templates web/static
var Files embed.FS
