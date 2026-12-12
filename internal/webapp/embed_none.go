//go:build !webapp

package webapp

import "io/fs"

// embedded returns nil: without the "webapp" build tag, the binary holds no interface,
// whatever build/ contains.
func embedded() fs.FS {
	return nil
}
