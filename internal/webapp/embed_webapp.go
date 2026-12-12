//go:build webapp

package webapp

import (
	"embed"
	"io/fs"
)

// build holds the interface the CI extracted into build/ before compiling with -tags webapp.
//
//go:embed all:build
var build embed.FS

// embedded returns the files of build/.
func embedded() fs.FS {
	files, err := fs.Sub(build, "build")
	if err != nil {
		return nil
	}
	return files
}
