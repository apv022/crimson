// Package langkit holds what the script operations and the persistent kernels
// share: the tool definitions of Octave, Julia and Maxima and the helper files
// that collect plots, metrics and errors from user code.
package langkit

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/crimson/internal/tools"
)

//go:embed python octave julia
var files embed.FS

// Extract writes the helpers of a language into dir and returns their folder.
func Extract(lang, dir string) (string, error) {
	out := filepath.Join(dir, "crimson-"+lang)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", err
	}
	entries, err := fs.ReadDir(files, lang)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		b, err := files.ReadFile(lang + "/" + e.Name())
		if err != nil {
			return "", err
		}
		name := filepath.Join(out, e.Name())
		if err := os.WriteFile(name, b, 0o600); err != nil {
			return "", err
		}
		// Octave reads a file that is as new as itself again after "clear all",
		// and then the metrics kept so far are lost.
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(name, old, old); err != nil {
			return "", err
		}
	}
	return out, nil
}

func init() {
	tools.Define(tools.Def{ID: "octave", Name: "GNU Octave", Binaries: []string{"octave-cli"}, Env: "CRIMSON_OCTAVE",
		VersionRe: `version (\S+)`, License: "GPL-3.0-or-later", Homepage: "https://octave.org/", Domain: "math",
		Setup:   octaveHome,
		Install: map[string]string{"apt": "octave octave-control octave-signal", "pacman": "octave gnuplot"}})
	tools.Define(tools.Def{ID: "julia", Name: "Julia", Binaries: []string{"julia"}, Env: "CRIMSON_JULIA",
		VersionRe: `version (\S+)`, License: "MIT", Homepage: "https://julialang.org/", Domain: "math",
		Install: map[string]string{"pacman": "julia", "other": "conda-forge or julialang.org: julia (with juliaup, set CRIMSON_JULIA to the real julia program, not the launcher)"}})
	tools.Define(tools.Def{ID: "maxima", Name: "Maxima", Binaries: []string{"maxima"}, Env: "CRIMSON_MAXIMA",
		VersionRe: `Maxima (\d\S*)`, License: "GPL-2.0-or-later", Homepage: "https://maxima.sourceforge.io/", Domain: "math",
		Install: map[string]string{"apt": "maxima", "pacman": "maxima"}})
}

// octaveHome tells a relocated Octave, such as conda's, where its own
// functions are. Without it even mean() is missing there.
func octaveHome(t *tools.Tool) {
	prefix := filepath.Dir(filepath.Dir(t.Path))
	if st, err := os.Stat(filepath.Join(prefix, "share", "octave")); err == nil && st.IsDir() && prefix != "/usr" {
		t.Env = append(t.Env, "OCTAVE_HOME="+prefix, "OCTAVE_EXEC_HOME="+prefix)
	}
}

// OctaveArgs are the options every Octave run uses: no user or system start
// files, no history and no window.
func OctaveArgs(more ...string) []string {
	return append([]string{"--quiet", "--norc", "--no-history", "--no-window-system"}, more...)
}

// JuliaArgs are the options every Julia run uses.
func JuliaArgs(more ...string) []string {
	return append([]string{"--startup-file=no", "--history-file=no", "--color=no"}, more...)
}
