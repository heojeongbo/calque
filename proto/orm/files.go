// Package ormproto provides the public annotation sources shipped with calque.
// The files use package orm; the private calque.orm decoder is not included.
package ormproto

import (
	"embed"
	"io/fs"
)

//go:embed orm.proto orm/*.proto LICENSE README.md
var sources embed.FS

// Files returns read-only sources rooted at orm.proto, including their license
// and provenance. Use this filesystem as an import root, not as files to generate.
// Its contents are tied to the calque module version selected by the caller.
func Files() fs.FS { return sources }
