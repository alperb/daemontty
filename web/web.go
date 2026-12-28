package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

var FS, _ = fs.Sub(static, "static")
