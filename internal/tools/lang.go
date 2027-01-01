package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Rustup replaces a rustup shim with the program it stands for, because the
// shim needs the user's HOME, which solvers never see.
func Rustup(t *Tool) {
	real, err := filepath.EvalSymlinks(t.Path)
	if err != nil || filepath.Base(real) != "rustup" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, real, "which", filepath.Base(t.Path))
	cmd.Dir = neutral // a rust-toolchain file can name any folder as the toolchain
	out, err := cmd.Output()
	if p := strings.TrimSpace(string(out)); err == nil && filepath.IsAbs(p) {
		t.Path = p
	}
}

// GoModCache is where Go keeps downloaded modules (public source code), or
// "" when there is none.
func GoModCache() string {
	dir := os.Getenv("GOMODCACHE")
	if dir == "" {
		root := os.Getenv("GOPATH")
		if i := strings.IndexRune(root, os.PathListSeparator); i >= 0 {
			root = root[:i]
		}
		if root == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			root = filepath.Join(home, "go")
		}
		dir = filepath.Join(root, "pkg", "mod")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

// Compilers and build tools are defined here because several packages use
// them: the programming and embedded adapters, the terminal and the language
// servers.
func init() {
	const domain = "programming"
	Define(Def{ID: "go", Name: "Go", Binaries: []string{"go"}, Glob: []string{"/usr/local/go/bin/go"}, VersionArgs: []string{"env", "GOVERSION"},
		VersionRe: `go(\d\S*)`, License: "BSD-3-Clause", Homepage: "https://go.dev/", Domain: domain,
		Install: map[string]string{"apt": "golang-go", "pacman": "go", "other": "or https://go.dev/dl/"}})
	Define(Def{ID: "gcc", Name: "GCC (C)", Binaries: []string{"gcc"}, VersionArgs: []string{"-dumpfullversion"}, VersionRe: `(\d[\d.]*)`,
		License: "GPL-3.0 with runtime exception", Homepage: "https://gcc.gnu.org/", Domain: domain,
		Install: map[string]string{"apt": "build-essential", "pacman": "base-devel"}})
	Define(Def{ID: "g++", Name: "GCC (C++)", Binaries: []string{"g++"}, VersionArgs: []string{"-dumpfullversion"}, VersionRe: `(\d[\d.]*)`,
		License: "GPL-3.0 with runtime exception", Homepage: "https://gcc.gnu.org/", Domain: domain,
		Install: map[string]string{"apt": "build-essential", "pacman": "base-devel"}})
	Define(Def{ID: "make", Name: "GNU Make", Binaries: []string{"make"}, VersionRe: `GNU Make (\S+)`,
		License: "GPL-3.0", Homepage: "https://www.gnu.org/software/make/", Domain: domain,
		Install: map[string]string{"apt": "make", "pacman": "make"}})
	Define(Def{ID: "cmake", Name: "CMake", Binaries: []string{"cmake"}, VersionRe: `cmake version (\S+)`,
		License: "BSD-3-Clause", Homepage: "https://cmake.org/", Domain: domain,
		Install: map[string]string{"apt": "cmake", "pacman": "cmake"}})
	Define(Def{ID: "cargo", Name: "Cargo", Binaries: []string{"cargo"}, Glob: []string{"~/.cargo/bin/cargo"}, VersionRe: `cargo (\S+)`, Setup: Rustup,
		License: "MIT OR Apache-2.0", Homepage: "https://doc.rust-lang.org/cargo/", Domain: domain,
		Install: map[string]string{"apt": "cargo", "pacman": "rust", "other": "or https://rustup.rs/"}})
	Define(Def{ID: "rustc", Name: "rustc", Binaries: []string{"rustc"}, Glob: []string{"~/.cargo/bin/rustc"}, VersionRe: `rustc (\S+)`, Setup: Rustup,
		License: "MIT OR Apache-2.0", Homepage: "https://www.rust-lang.org/", Domain: domain,
		Install: map[string]string{"apt": "rustc", "pacman": "rust", "other": "or https://rustup.rs/"}})
}
