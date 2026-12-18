// Package web holds the built web UI (npm run build writes dist/), embedded
// in orchyd so there is one thing to install.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built UI, or nil if it hasn't been built.
func Dist() fs.FS {
	sub, _ := fs.Sub(dist, "dist")
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
