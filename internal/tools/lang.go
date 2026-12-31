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
	out, err := exec.CommandContext(ctx, real, "which", filepath.Base(t.Path)).Output()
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
