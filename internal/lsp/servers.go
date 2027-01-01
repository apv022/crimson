package lsp

import (
	"os"
	"path/filepath"

	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{ID: "clangd", Name: "clangd", Binaries: []string{"clangd"}, VersionRe: `clangd version (\S+)`,
		License: "Apache-2.0 WITH LLVM-exception", Homepage: "https://clangd.llvm.org/", Domain: "programming",
		Install: map[string]string{"apt": "clangd", "pacman": "clang"}})
	tools.Define(tools.Def{ID: "gopls", Name: "gopls", Binaries: []string{"gopls"}, Glob: []string{"~/go/bin/gopls"}, VersionArgs: []string{"version"},
		VersionRe: `gopls v?(\S+)`, License: "BSD-3-Clause", Homepage: "https://go.dev/gopls/", Domain: "programming",
		Install: map[string]string{"apt": "gopls", "pacman": "gopls", "other": "go install golang.org/x/tools/gopls@latest"}})
	tools.Define(tools.Def{ID: "rust-analyzer", Name: "rust-analyzer", Binaries: []string{"rust-analyzer"}, VersionRe: `rust-analyzer (\S+)`,
		License: "MIT OR Apache-2.0", Homepage: "https://rust-analyzer.github.io/", Domain: "programming", Setup: tools.Rustup,
		Install: map[string]string{"pacman": "rust-analyzer", "other": "rustup component add rust-analyzer"}})
}

// spec says how to run one language's server.
type spec struct {
	language string
	// trust is set for servers that run code from the project by design.
	trust string
	find  func(*tools.Registry) (*tools.Tool, error)
	args  []string
	// also lists tools the server calls, put on its PATH when present.
	also []string
	// env gets the private home folder.
	env func(home string) []string
}

func byID(id string) func(*tools.Registry) (*tools.Tool, error) {
	return func(r *tools.Registry) (*tools.Tool, error) { return r.Find(id) }
}

var clangd = spec{language: "cpp", find: byID("clangd"),
	// The project is read-only here, so there is nowhere to keep an index.
	// --query-driver is never passed: it runs compilers a project can name.
	args: []string{"--background-index=false", "--log=error", "--pch-storage=memory"}}

var specs = map[string]spec{
	"c":   clangd,
	"cpp": clangd,
	"python": {language: "python", args: []string{"-E", "-m", "pylsp"},
		find: func(r *tools.Registry) (*tools.Tool, error) {
			t, err := r.Python("pylsp", "pylsp.python_lsp")
			if err != nil {
				return nil, &tools.MissingError{ID: "pylsp", Name: "python-lsp-server",
					Hint: "Ubuntu/Debian: python3-pylsp python3-pyflakes; Arch: python-lsp-server python-pyflakes; or pip install python-lsp-server pyflakes"}
			}
			return t, nil
		}},
	"go": {language: "go", find: byID("gopls"), args: []string{"serve"}, also: []string{"go"},
		env: func(home string) []string {
			// Go's telemetry is switched by a file, not by the environment.
			if mode, err := safepath.Resolve(home, ".config/go/telemetry/mode", true); err == nil {
				_ = os.WriteFile(mode, []byte("off\n"), 0o600)
			}
			env := []string{"GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0"}
			if m := tools.GoModCache(); m != "" {
				env = append(env, "GOMODCACHE="+m)
			}
			return env
		}},
	"rust": {language: "rust", find: byID("rust-analyzer"), also: []string{"cargo"},
		trust: "rust-analyzer runs the project's build scripts and macros; open it only for a project you trust",
		env: func(home string) []string {
			return []string{"CARGO_TARGET_DIR=" + filepath.Join(home, "target"), "CARGO_NET_OFFLINE=true", "CARGO_HOME=" + filepath.Join(home, "cargo")}
		}},
}

func (s spec) readOnly() []string {
	if s.language == "go" {
		if m := tools.GoModCache(); m != "" {
			if _, err := os.Stat(m); err == nil {
				return []string{m}
			}
		}
	}
	return nil
}
