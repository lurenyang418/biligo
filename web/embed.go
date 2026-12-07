package web

import "embed"

// Files contains the generated frontend and a fallback for backend-only builds.
//
//go:embed all:dist placeholder.html
var Files embed.FS
