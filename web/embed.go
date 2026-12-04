// Package web embeds the built React dashboard so the binary serves its own UI.
package web

import "embed"

// Dist is the Vite build output. `make build` regenerates it before compiling.
//
//go:embed all:dist
var Dist embed.FS
