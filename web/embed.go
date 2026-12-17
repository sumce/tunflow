//go:build embedweb

// Package web exposes the built TunFlow WebUI to the Go controller.
//
// Build the frontend with `npm run build` and then compile the controller with
// `-tags embedweb` to serve the embedded assets from a single binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// Assets returns the built WebUI rooted at web/dist.
func Assets() fs.FS {
	assets, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil
	}
	return assets
}

// Embedded reports whether WebUI assets were compiled into the binary.
func Embedded() bool {
	return true
}
