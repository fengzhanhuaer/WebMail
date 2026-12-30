package thunderweb

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var embeddedWebFS embed.FS

// WebDistFS returns the sub-filesystem rooted at web/dist.
func WebDistFS() (fs.FS, error) {
	return fs.Sub(embeddedWebFS, "web/dist")
}
