//go:build !embedweb

// Package web exposes the built TunFlow WebUI to the Go controller.
package web

import "io/fs"

// Assets returns nil when the binary was built without the embedweb tag.
func Assets() fs.FS {
	return nil
}

// Embedded reports whether WebUI assets were compiled into the binary.
func Embedded() bool {
	return false
}
