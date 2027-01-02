// Package crimson embeds the web interface and the example projects into the
// crimson binary.
package crimson

import (
	"embed"
	"io/fs"
)

//go:embed LICENSE THIRD-PARTY-NOTICES.md
var notices embed.FS

// Licenses is Crimson's licence followed by the notices of what it contains.
func Licenses() string {
	own, _ := notices.ReadFile("LICENSE")
	others, _ := notices.ReadFile("THIRD-PARTY-NOTICES.md")
	return string(others) + "\n\n---\n\n" + string(own)
}

//go:embed web
var webFS embed.FS

//go:embed all:examples
var examplesFS embed.FS

//go:embed skills
var skillsFS embed.FS

// Skills holds the agent skills, one folder each (docs/ADAPTERS.md).
func Skills() fs.FS { s, _ := fs.Sub(skillsFS, "skills"); return s }

// Version is set at build time with -ldflags "-X github.com/apv022/crimson.Version=...".
var Version = "0.2.0-dev"

// Web is the static UI (index.html at the root).
func Web() fs.FS { s, _ := fs.Sub(webFS, "web"); return s }

// Examples holds example projects, one folder each.
func Examples() fs.FS { s, _ := fs.Sub(examplesFS, "examples"); return s }

// Icon is the app icon.
func Icon() ([]byte, error) { return webFS.ReadFile("web/mark.svg") }
