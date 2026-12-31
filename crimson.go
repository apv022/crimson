// Package crimson embeds the workbench's web UI, solver helper scripts and
// example projects into the crimson binary.
package crimson

import (
	"embed"
	"io/fs"
)

//go:embed web
var webFS embed.FS

//go:embed solvers/*.py
var solversFS embed.FS

//go:embed all:examples
var examplesFS embed.FS

// Version is set at build time with -ldflags "-X github.com/apv022/crimson.Version=...".
var Version = "0.2.0-dev"

// Web is the static UI (index.html at the root).
func Web() fs.FS { s, _ := fs.Sub(webFS, "web"); return s }

// Solvers holds the Python helper scripts written out at startup.
func Solvers() fs.FS { s, _ := fs.Sub(solversFS, "solvers"); return s }

// Examples holds example projects, one folder each.
func Examples() fs.FS { s, _ := fs.Sub(examplesFS, "examples"); return s }

// Icon is the app icon.
func Icon() ([]byte, error) { return webFS.ReadFile("web/mark.svg") }
