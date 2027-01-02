# Software bill of materials

For version 0.3.0. Four groups matter: what is compiled into the binary,
what the desktop build links, the solver packs that the complete package ships,
and the separate programs that Crimson starts when it finds them on the system.
**The packs have their own list, with licence, hash and source of each component:
[PACKS-SBOM.md](PACKS-SBOM.md).**

To check the first group against a binary:

```sh
go version -m dist/crimson     # the modules inside a binary
go list -m all                 # the whole module graph
```

## In the binary

| Component | Version | Licence | Where |
| --- | --- | --- | --- |
| Crimson | 0.3.0 | AGPL-3.0 | This repository |
| Go standard library and runtime | 1.27.5 | BSD-3-Clause | The Go toolchain. Includes its own copies of parts of `golang.org/x/crypto`, `net`, `sys` and `text`, same licence |
| `github.com/apv022/sol` | v0.3.43, `h1:TFwMhJlhBvaOirYIvcaxk/XnbkN13i+d2JPmb7HXSw4=` | Apache-2.0 | Only the package `sdk/go/sol` is compiled in |
| `github.com/klauspost/compress` | v1.21.0, `h1:sGk6j2IOVftytfzKQhHFlCqk29knNsn5S4tp4k0vNGw=` | BSD-3-Clause, with parts under Apache-2.0 and MIT | The zstd decoder, for solver packs |
| UI kit (`github.com/apv022/ui-kit`) | 1.2, commit 7ccf11b | MIT | `web/vendor/uikit`, unmodified source files, embedded in the binary |

Both builds contain the same modules. The interface has no other JavaScript or
CSS library, no fonts and nothing loaded from elsewhere. The example projects
are embedded too; `curve-fit` includes two data sets published by NIST, a work
of the US government.

### Module graph only

`go list -m all` also names these modules. They are requirements of the Sol
module's other parts. No package of theirs is compiled into Crimson (checked
with `go list -deps ./cmd/crimson`, with and without the `desktop` tag).

| Module | Version | Licence |
| --- | --- | --- |
| `github.com/apv022/sol-calendar` | v0.0.0-20261220014257-84a55a0dd184 | Apache-2.0 |
| `github.com/apv022/sol-files` | v0.0.0-20261224015439-c7859b493290 | Apache-2.0 |
| `github.com/apv022/sol-nostr` | v0.0.0-20261229034829-f46558470987 | Apache-2.0 |
| `github.com/apv022/sol-notes` | v0.0.0-20261226014323-19d0f21c93dc | Apache-2.0 |
| `github.com/apv022/sol-photos` | v0.0.0-20261224012603-02a7b8c38bd5 | Apache-2.0 |
| `github.com/apv022/sol-tasks` | v0.0.0-20261220014250-e2abb7556578 | Apache-2.0 |
| `github.com/google/btree` | v1.1.2 | Apache-2.0 |
| `golang.org/x/crypto` | v0.60.0 | BSD-3-Clause |
| `golang.org/x/net` | v0.64.0 | BSD-3-Clause |
| `golang.org/x/sys` | v0.50.0 | BSD-3-Clause |
| `golang.org/x/time` | v0.7.0 | BSD-3-Clause |
| `golang.zx2c4.com/wintun` | v0.0.0-20230126152724-0fa3db229ce2 | MIT |
| `golang.zx2c4.com/wireguard` | v0.0.0-20261024220952-b3bc704ef0ee | MIT |
| `gvisor.dev/gvisor` | v0.0.0-20250503011706-39ed1f5ac29c | Apache-2.0 |

Licences were read from the licence file of each module at that version, in the
Go module cache.

## Linked by the desktop build

The window links these from the system when they are there, else from the desktop
pack (versions in PACKS-SBOM.md).

| Library | Tested version | Licence |
| --- | --- | --- |
| GTK 3 | 3.24.41 | LGPL-2.0-or-later |
| WebKitGTK 4.1 and JavaScriptCoreGTK | 2.52.6 | Mostly LGPL-2.0-or-later, LGPL-2.1-or-later and BSD-style parts |

They bring their own dependencies, about 130 shared libraries on Ubuntu 24.04
(`ldd dist/crimson-desktop`). The headless build links nothing.

## Separate programs

Crimson starts these as their own processes and exchanges files and text with
them. It contains none of their code. These are the versions found and tested on
a system; the complete package brings its own in the packs, which come first.
All are optional. Licences come from the Debian copyright files, conda-forge package
data or the upstream projects; large programs also contain parts under other
licences.

| Program | Tested version | Licence | Used for |
| --- | --- | --- | --- |
| bubblewrap | 0.9.0 | LGPL-2.0-or-later | Isolation |
| util-linux (`prlimit`) | 2.39.3 | GPL-2.0-or-later and others | Resource limits |
| Git | 2.43.0 | GPL-2.0 | Version control |
| Python | 3.12.3 | PSF-2.0 | Numerics, scripts |
| NumPy | 1.26.4 | BSD-3-Clause | Numerics |
| SciPy | 1.11.4 | BSD-3-Clause | Numerics |
| SymPy, mpmath | 1.12, 1.2.1 | BSD-3-Clause | Symbolic math |
| matplotlib | 3.6.3 | PSF-based | Figures from scripts |
| GNU Octave | 8.4.0 | GPL-3.0-or-later | Scripts, kernel |
| gnuplot | 6.0.0 | gnuplot licence | Octave figures |
| Julia | 1.13.6 | MIT | Scripts, kernel |
| Maxima | 5.46.0 | GPL-2.0-or-later | Second check of symbolic results |
| ngspice | 42 | BSD-3-Clause, with GPL and LGPL parts | Circuits |
| KiCad (`kicad-cli`) | none: untested with 8 or newer | GPL-3.0-or-later | Rule checks |
| FreeCAD, with OpenCASCADE | 26.3.0, 8.0.1 | LGPL-2.1-or-later, LGPL-2.1-only | CAD |
| OpenSCAD | 2021.01 | GPL-2.0-or-later with a CGAL exception | CAD |
| Gmsh | 4.12.1 | GPL-2.0-or-later with an exception | Meshing |
| CalculiX | 2.21 | GPL-2.0 | Finite elements |
| OpenFOAM | 1912, 2412 | GPL-3.0 | Fluid dynamics |
| OpenModelica | 1.28.0 | OSMC-PL | Modelica |
| FMPy | 0.3.32 | BSD-2-Clause | FMUs |
| MuJoCo | 4.2.0 | Apache-2.0 | Robots and mechanisms; its wheel uses NumPy 2.6.0 here |
| avr-gcc, avr-libc | 7.3.0, 2.0.0 | GPL-3.0 with the runtime exception; BSD-3-Clause | Firmware |
| simavr | 1.6 | GPL-3.0 | Simulated board, see below |
| AVRDUDE | 7.1 | GPL-2.0-or-later | Writing firmware |
| Arduino CLI | 1.6.1 | GPL-3.0 | Sketches |
| Arduino AVR core, arduino-ctags | 1.8.6, 5.8 | LGPL-2.1, GPL-2.0-or-later | Sketches |
| GCC | 13.3.0 | GPL-3.0 with the runtime exception | C, C++ |
| GNU Make | 4.3 | GPL-3.0-or-later | Builds |
| CMake | 3.28.3 | BSD-3-Clause | Builds |
| Go, gopls | 1.27.5, 0.25.0 | BSD-3-Clause | Go projects |
| Cargo, rustc, rust-analyzer | 1.100.1 | MIT or Apache-2.0 | Rust projects |
| clangd | 18.1.3 | Apache-2.0 with the LLVM exception | C and C++ in the editor |
| pytest, python-lsp-server | 9.1.1, 1.10.0 | MIT | Python tests and editor |

`crimson do tools` prints the programs found on a computer with their versions
and the licence recorded for each. It does not list Python packages, bubblewrap,
prlimit or gnuplot.

One case is not only a separate program: for `avr.simulate`, Crimson compiles
its own `board.c` on the user's computer against the installed simavr library.
The result combines AGPL-3.0 and GPL-3.0 code, which section 13 of both licences
allows. It stays in the run's folder.

## Compatibility with AGPL-3.0

How it was checked:

1. The modules in each binary were listed from the binary with `go version -m`,
   and the compiled packages with `go list -deps`.
2. Each licence file was read at the exact version used, rather than taken from
   a package index.
3. The licences found were compared with the Free Software Foundation's
   [licence list](https://www.gnu.org/licenses/license-list.html): Apache-2.0,
   BSD-3-Clause and MIT code can all be included in a work under version 3 of
   the GPL or AGPL, as long as their notices are kept.
4. GTK and WebKitGTK are linked dynamically under the LGPL, which permits it.
5. Solvers are run as separate programs through files and pipes. This is the
   usual reading of when the GPL does not extend to the caller.

This is an engineering check, not legal advice. Nobody should bundle a solver
with Crimson without checking its licence first; OpenModelica's OSMC-PL in
particular is not a standard licence.

The notices that must go with a binary are in
[THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md). The binary does not contain
them, so a release has to ship that file and `LICENSE` beside it.
