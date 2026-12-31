# Programming

Builds and tests source code with the compilers already on the machine, offers
a terminal in the project, and connects the editor to language servers.
Crimson installs and downloads nothing.

## Operations

All of these run code from the project, so all have risk `code`: an agent needs
the owner's approval, or a project where the owner lets agents run code.

| Operation | What it does | Needs |
| --- | --- | --- |
| `go.build` | `go build -trimpath` of a module, also for another `goos`/`goarch` | Go |
| `go.test` | `go test` with vet and statement coverage | Go |
| `cc.build` | Compiles the C and C++ files of a folder with GCC; can run the program | GCC |
| `make.build` | Runs a Makefile target | GNU Make |
| `cmake.build` | Configures and builds out of tree; can run CTest | CMake, Make |
| `python.test` | pytest or unittest | Python 3 |
| `cargo.build`, `cargo.test` | Cargo, offline | Cargo, rustc, GCC as the linker |
| `code.reproducible` | Builds twice from scratch and compares the outputs | those of the build system |

Common behaviour:

- `dir` is a folder in the project (not the project's root). It is copied into
  the run with every file hashed, and built there, so a build never changes the
  project. Folders called `runs` and `.git` inside it are left out.
- Programs, libraries and archives end up in `out/` with their SHA-256. Compiler
  versions are in the run's record.
- Compiler errors become diagnostics with project file and line. GCC, its
  linker, Make, CMake, Go and Cargo messages are understood.
- A run with a failing test is a failed run. Its table, metrics and
  diagnostics are still there.
- `SOURCE_DATE_EPOCH` is fixed at 2000-01-01, and build paths are mapped away
  where the compiler can do it.
- A program run by `cc.build` can print `@@metric name value unit` lines, which
  become metrics for checks and sweeps.

## Limits

- No network. Go modules must be vendored or already in the machine's module
  cache (mounted read-only). Cargo dependencies must be vendored: the user's
  Cargo folder is not mounted, because it can hold credentials.
- Every build starts with empty caches. For Go that means compiling the used
  parts of the standard library each time: about 10 seconds on the 4-core test
  machine.
- `code.reproducible` shows that this machine makes the same bytes twice, in two
  folders. It does not show that another machine would.
- CMake uses the Makefile generator only. No Meson, Bazel, Ninja, Clang
  toolchain selection, cross compilers (except Go, and AVR in
  [embedded](embedded.md)) or debuggers.
- `cargo test` gives no time per test. Go coverage is the plain mean over packages.
- pytest runs with plugin autoloading off.

## Terminal

A login-free `bash` in the project folder, in a bubblewrap sandbox: the project
is writable, system programs are read-only, HOME is private to the project and
kept in Crimson's state folder, there is no network, and nothing is inherited
from Crimson's environment. `.git/config` and `.git/hooks` are read-only,
because they could make Git run a program later outside the sandbox; use the Git
actions to change them. (A project that is not a repository yet has nothing to
protect: a `git init` in the terminal can write both.) There is no memory or
process-count limit. What is typed and printed is never logged; the activity log
only says that a terminal was opened. Linux only.

## Language servers

| Language | Server | Notes |
| --- | --- | --- |
| C, C++ | clangd | no index on disk; put `compile_commands.json` in the project for include paths. `--query-driver` is never passed |
| Go | gopls | offline, with the machine's module cache |
| Python | pylsp | diagnostics need pyflakes or another of its optional linters |
| Rust | rust-analyzer | runs build scripts and macros, so it needs `trust` |

They see the project read-only, have a private HOME and no network. Files the
editor names must be inside the project; a server may still point to system
headers. A `Cargo.lock` has to exist, since rust-analyzer cannot write one.

## Versions tested

Ubuntu 24.04 on x86-64: Go 1.27.5, GCC 13.3.0, GNU Make 4.3, CMake 3.28.3,
Python 3.12.3 (unittest, pylsp 1.10.0 with pyflakes 3.2.0), Python 3.13.18 with
pytest 9.1.1, Cargo and rustc 1.100.1, clangd 18.1.3, gopls 0.25.0,
rust-analyzer 1.100.1. Arch was not tested.

## Install

| | Ubuntu, Debian | Arch |
| --- | --- | --- |
| Go | `golang-go`, or go.dev/dl | `go gopls` |
| C, C++ | `build-essential cmake clangd` | `base-devel cmake clang` |
| Python | `python3 python3-pytest python3-pylsp python3-pyflakes` | `python python-pytest python-lsp-server python-pyflakes` |
| Rust | `cargo`, or rustup | `rust rust-analyzer` |

Licences: Go and gopls BSD-3-Clause; GCC GPL-3.0 with the runtime exception;
Make GPL-3.0; CMake BSD-3-Clause; Cargo, rustc and rust-analyzer MIT or
Apache-2.0; clangd Apache-2.0 with the LLVM exception; pytest and pylsp MIT.

## Upstream documentation

- Go command: https://pkg.go.dev/cmd/go
- SOURCE_DATE_EPOCH: https://reproducible-builds.org/specs/source-date-epoch/
- Language Server Protocol: https://microsoft.github.io/language-server-protocol/
- rust-analyzer security: https://rust-analyzer.github.io/book/security.html
- clangd configuration: https://clangd.llvm.org/config
