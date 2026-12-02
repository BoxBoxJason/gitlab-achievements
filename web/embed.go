// Package web embeds the built frontend from dist (npm run build). Without
// a build, dist only holds a placeholder.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built frontend, rooted at its index.html.
func Dist() fs.FS {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		// dist is embedded, so fs.Sub cannot fail.
		panic(err)
	}

	return root
}
