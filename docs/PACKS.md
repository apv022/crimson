# Solver packs

Crimson's solvers come in packs: one file each, built from pinned upstream
packages, unpacked into the user's own data folder. Nothing is downloaded when
Crimson is installed or runs, nothing needs root, and nothing outside Crimson's
folders changes.

<!-- packs -->
| Pack | Holds | File | Unpacked | glibc |
| --- | --- | --- | --- | --- |
| `core` | Python with NumPy, SciPy, SymPy and Matplotlib, GNU Octave, Maxima, ngspice, Gmsh, CalculiX, MuJoCo, FMPy, gnuplot, git and bubblewrap. | 244 MB | 913 MB | 2.27 |
| `cad` | FreeCAD without its window: parametric solids, STEP and IGES, drawings of bodies as meshes. Needs core. | 59 MB | 335 MB | 2.17 |
| `cfd` | OpenFOAM v2412 with its meshing tools, solvers and functions, on one computer. | 98 MB | 569 MB | 2.25 |
| `desktop` | WebKitGTK and GTK, for Crimson's own window. Without it Crimson opens in your browser. | 166 MB | 657 MB | 2.34 |
| `embedded` | avr-gcc and avr-libc for AVR boards such as the Arduino Uno, the simavr simulator and AVRDUDE. | 25 MB | 289 MB | its own |
| `julia` | The Julia language with its standard library, for scripts and notebooks. | 186 MB | 1030 MB | 2.17 |
| `kicad` | kicad-cli: rule checks of schematics and boards, netlists, Gerber files and drawings. | 82 MB | 269 MB | its own |
| `modelica` | OpenModelica's compiler and simulation libraries, with the C compiler, linker and make that it builds models with. | 122 MB | 553 MB | 2.25 |
| `openscad` | Solid models written as OpenSCAD programs. | 41 MB | 129 MB | its own |
| all | 704 components | 1.02 GB | 4.75 GB | |
<!-- /packs -->

The component lists, licences and sources are in [PACKS-SBOM.md](PACKS-SBOM.md).

## Using them

- `install.sh` and `crimson setup` unpack them. `crimson setup --list` shows
  them, `--only core,cad` chooses, `--repair` writes one again.
- Agents and the Tools page use the actions `packs`, `pack_install`,
  `pack_verify` and `pack_remove` (destructive, so an agent needs approval).
- A server or Sol app that finds packs in `packs/` beside its program, not
  unpacked yet, unpacks them in the background and says so under Tools.
  A Sol app installed from the complete folder (`sol app install .`) keeps the pack
  files too, 1 GB more than `install.sh`, which gives Sol an app without packs.
- They are in `~/.local/share/crimson/packs`; `CRIMSON_PACKS` names another
  folder. The path may have no spaces and at most about 170 characters.
- Order of search: the variable of one tool (`CRIMSON_CCX`, ...), the packs, `PATH`,
  the module folders. Versions come from the pack, so nothing runs at start.

Compilers for user programs (gcc, Go, Rust, CMake, language servers) are not in
packs: they belong to the user's system. The C compiler in the modelica pack is
there for OpenModelica and is not offered as gcc.

## What the computer must have

- Linux on x86-64 with SSE4.2 (x86-64-v2, any processor since about 2009). The
  solver is told not to pick builds for newer processors. In a virtual machine
  the processor type must not hide it ("host" in Proxmox).
- glibc as in the table; the newest of them counts only for its own pack.
  `embedded`, `kicad` and `openscad` bring their own C library and run with any. Alpine
  (musl) is not supported.
- `sh`, and `prlimit` (util-linux) for limits on time and memory.
- For the sandbox: a kernel that lets users make namespaces. core has
  bubblewrap; the system's own is tried first, because Ubuntu 24.04 and later
  let only programs with an AppArmor profile make namespaces. Where neither
  works Crimson says so under Tools and uses process limits alone, or refuses,
  as the setting says.
- For the window: X11 or Wayland. The system's WebKitGTK is used when it is
  there, else the desktop pack with the system's graphics driver, else with
  the pack's software driver. Without any of them, the browser.

## The file

`NAME-VERSION.pack` is a tar archive compressed with zstd (window 128 MB).
Its first member is `manifest.json`; the others are files named in it.

| Field | Meaning |
| --- | --- |
| `format` | `crimson-pack/1` |
| `name`, `version`, `title`, `summary`, `arch`, `glibc`, `requires` | what it is and needs |
| `prefix` | the 200-character stand-in for the folder it is unpacked into |
| `size` | bytes on the disk, without what it shares with another pack |
| `tools` | id, path, version, environment (`{pack}` is its folder), and arguments that try the program |
| `modules` | Python modules that studies may ask for |
| `components` | name, version, licence, home page, download and its SHA-256, source with hash, recipe |
| `files` | `p` path, `s` size, `h` SHA-256, `x` executable, `l` link target, `r` how paths in it are changed, `same`/`from` the same file in this or another pack |

The SHA-256 of the manifest is the pack's id. `internal/packs/known.json` holds
the ids of the packs that a Crimson was built with, and only those are accepted:
a pack is a set of programs, and an agent must not be able to bring its own.
So a changed file, a changed list and a foreign pack are all refused.

Unpacking (`internal/packs`):

1. refuse another processor or too old a glibc, a path that is too long or has
   special characters, too little disk space, a folder that cannot be written;
2. take a lock on the folder, which the system releases if Crimson dies;
3. unpack under a hidden name through `os.Root`, so no name or link can lead
   out; check every size and hash;
4. put the real folder where the stand-in was: in texts as it is, in programs
   inside the same C string, filled up with zeros;
5. link the files that another pack has, after checking their hash;
6. sync the file system, rename the folder, start every program once;
7. only then write `active.json`, which says which version is used.

An older version stays until the new one has passed, then `crimson setup`
deletes it, or `pack_remove` with its folder name. A crash at any step leaves
hidden folders, deleted next time, or a folder that is tried again.
`pack_verify` hashes everything once more.

## Building

```sh
export CRIMSON_PACKS_WORK=/big/disk       # 12 GB of downloads and trees
make packs                                # dist/packs and docs/PACKS-SBOM.md
make dist                                 # the folder, the .tar and its hash
```

`packaging/recipe.toml` says what goes in; `packaging/lock.json` names every input
with its address, size and SHA-256 (conda-forge, PyPI, Ubuntu 26.04 and one
GitHub release). `packs.py` uses Python's standard library only and, for the
trees, patchelf and zstd from the lock. Needed on the building computer: Python
3.11, `dpkg-deb`, a `zstd` program for the first unpacking, and for the window program Go with
`libgtk-3-dev` and `libwebkit2gtk-4.1-dev`. The order matters: packs first, then
Crimson, because Crimson embeds their ids.

- The same lock gives the same bytes. Two full builds of all nine packs were
  compared on 2 January 2027. The level of compression changes the file but not the id
  (`CRIMSON_PACKS_LEVEL=3` for quick builds).
- To update: change the recipe if needed, run
  `MICROMAMBA=/path/to/micromamba python3 -I packaging/packs.py lock [NAME]`, build, run the tests below,
  commit lock.json, known.json and PACKS-SBOM.md together. Raise `version` in the recipe.
- A pack is cut from a tree of linked upstream packages: whole packages, chosen
  files, and every library that their programs name (from the ELF headers).
  Libraries that are only opened at run time must be listed; the build
  cannot see them. Headers, static libraries, manuals, tests, translations and
  windows are left out.
- conda's install scripts do not run. What they would do is done in `packs.py`:
  Octave's package list, GTK's lists, Python entry points, `#!` lines, Python
  bytecode.
- Changes to upstream files: Maxima's `defsystem.lisp`, so that add-ons load
  from source where ECL would want a C compiler (`[[patch]]` in the recipe);
  search paths and the loader in the Ubuntu programs (patchelf).
- `embedded` has one program of our own, the simulated board
  (`internal/adapters/embedded/sim/board.c`), built with the compiler of the
  modelica pack. Crimson uses it only if it was built from the source it has itself.

## Testing

```sh
CRIMSON_TEST_PACKS=dist/packs go test ./internal/packs    # unpack, check and try real packs
python3 scripts/run_examples.py path/to/crimson rlc       # every study of chosen examples
```

`scripts/packs_offline.sh` makes a bare Ubuntu with no Python, compiler, Octave
or Git and no network, installs the distribution there and runs the examples.

## Licences

Every pack has the licence texts of its components in `share/licenses`, and the
SBOM names the exact source of each: the upstream archive with its hash and the
conda-forge recipe at its commit, or Ubuntu's complete source package. The GPL
programs (Octave, Gmsh, CalculiX, Maxima, Ghostscript (AGPL), OpenFOAM, GCC, KiCad,
OpenSCAD, simavr, AVRDUDE, Git) run as separate programs. OpenModelica is used under
the AGPL option of the OSMC public licence. **Whoever passes on the packs must also offer
these sources**, for example by keeping a copy of them next to the download:
the addresses in the SBOM are other people's servers.

## Not in the packs, and why

| What | Reason |
| --- | --- |
| Arduino CLI and its cores | Not in the sources used here; the cores come from Arduino's own package index at run time. `avr.build` covers the same boards without it |
| Arduino libraries | As above |
| gcc, g++, CMake, Go, Rust, language servers for user code | Another 2 to 3 GB that only programming studies use; the system's own are found |
| Maxima's `lapack` add-on | Compiled Fortran that ECL needs a C compiler for. NumPy, SciPy and Octave do the same work |
| KiCad's window, symbol, footprint and 3-D libraries | Crimson uses `kicad-cli` on existing projects; the libraries are over 1 GB |
| FreeCAD's window, FEM, CAM and BIM parts | Only its geometry is used |
| OpenFOAM's tutorials, `wmake` and headers | They are for building own solvers |
| Parallel OpenFOAM and CUDA | No study uses them |
| Modelica libraries besides the standard library 4.1.0 | They would come from OpenModelica's package server |
| Windows, macOS and ARM | The packs are for x86-64 Linux; the lock has one platform |
