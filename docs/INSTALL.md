# Install

Crimson runs on Linux. There are no packages or released binaries of this
version yet; build it from a checkout. Unless a line says "untested", the
commands here were run on Ubuntu 24.04 on x86-64. The code also compiles for
arm64, where it was not run.

- [Build](#build)
- [Desktop](#desktop)
- [Server](#server)
- [Sol app](#sol-app)
- [Agents](#agents)
- [Solvers](#solvers)
- [Files, settings and removal](#files-settings-and-removal)

## Build

Needs Go 1.27.5 or newer from <https://go.dev/dl/> (Ubuntu 24.04 packages 1.22)
and Make. The first build downloads one Go module.

```sh
make headless      # dist/crimson: static binary, no graphics libraries
make desktop       # dist/crimson-desktop: the same with a window
make test          # go vet and all tests; solver tests are skipped without the solver
```

`make desktop` also needs a C compiler and the development files of GTK 3 and
WebKitGTK 4.1:

```sh
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

Arch (names unverified): `base-devel gtk3 webkit2gtk-4.1`.

Put the binary on your PATH:

```sh
install -Dm755 dist/crimson ~/.local/bin/crimson
```

Install two small programs for isolation. Without bubblewrap, jobs can read your
files and use the network ([SECURITY.md](SECURITY.md#when-bubblewrap-is-missing)).

```sh
sudo apt install bubblewrap util-linux      # Arch (unverified): bubblewrap util-linux
crimson doctor                              # second line: "Isolation: bubblewrap"
```

## Desktop

```sh
dist/crimson-desktop app
```

This opens the window and starts a background server if there is none. Jobs go
on after the window closes; `crimson stop` ends the server and its jobs. Without
arguments, the desktop build opens the window when there is a display.

On a computer that only runs the binary, Ubuntu needs `libgtk-3-0t64
libwebkit2gtk-4.1-0`, and `xdg-utils` to open outside links. The window was
tested on a virtual X11 display; Wayland and real graphics hardware are
untested. If it stays blank, try `WEBKITWINDOW_GPU=0`.

The headless build works with a browser instead: `crimson app` prints the
address to open. There is no desktop menu entry yet.

## Server

```sh
crimson serve
```

It listens on 127.0.0.1:7340, or on a free port if that one is taken, and prints
a sign-in link. Keep the link private: it signs in as the owner until `owner.key`
in the state folder is deleted.

| Flag | Meaning |
| --- | --- |
| `--listen ADDRESS:PORT` | Another address. Anything but loopback also needs `--allow-remote` |
| `--allow-host NAME` | Another host name the server answers to, for a proxy or a LAN name |
| `--root FOLDER` | Only open projects under this folder (repeatable) |
| `--quiet` | Do not print the sign-in link |

One server runs per state folder. Set `CRIMSON_HOME` to run another.

**From another computer.** Crimson has no TLS. Keep it on loopback and forward
the port over SSH (untested with a real remote machine):

```sh
ssh -L 7340:127.0.0.1:7340 you@server
```

Then open the printed link on your own computer. To listen on a private network
instead, for example a VPN:

```sh
crimson serve --listen 0.0.0.0:7340 --allow-remote --allow-host 10.0.0.5
```

The printed link names 127.0.0.1; replace it with the address you allowed. The
terminal is switched off for other devices until the owner turns it on, on the
server itself:

```sh
crimson do save_settings --remote-terminal true
```

**As a service** (untested unit file, `~/.config/systemd/user/crimson.service`):

```ini
[Unit]
Description=Crimson

[Service]
ExecStart=%h/.local/bin/crimson serve --quiet
Restart=on-failure

[Install]
WantedBy=default.target
```

A service often has a shorter PATH than your shell. If it misses a solver, set
the solver's variable from the [table below](#solvers) in the unit. Run Crimson
as an ordinary user, never as root.

## Sol app

With [Sol](https://github.com/apv022/sol) on the computer that has the solvers:

```sh
crimson sol-install /tmp/crimson-app      # or: make sol-app, which writes dist/sol-app
sol app install /tmp/crimson-app
sol open crimson
```

Use the headless build. To update, run both commands again. Sol signs callers
in; only your own devices and agents are accepted. Tested with Sol 0.3.43 on one
computer over loopback; opening it from a second paired device is untested.

- Projects are in `~/Crimson`, shared with a desktop Crimson of the same user.
- Approvals, settings and trust are separate from the desktop's. They are in the
  app's data folder under Sol, so decide approvals on the page opened through
  Sol.
- The terminal stays off under Sol. The interface has no switch for it: it takes
  the `remote_terminal` setting in that separate state.
- Crimson does not read `CRIMSON_HOME` or `CRIMSON_PROJECTS` here.

From a shell, the actions are `sol do crimson.<action>`:

```sh
sol do crimson.project_create --name demo --example rlc
sol do crimson.run --project demo --study step-response --wait 20
```

## Agents

An agent is anything that should not have the owner's rights. It can run safe
operations and edit projects; running code, hardware and deleting wait for your
approval in Crimson (Approvals). [SECURITY.md](SECURITY.md#what-agents-can-and-cannot-do)
has the full list, and its limits.

### Through Sol, including Raygent

```sh
sol agent new raygent --scope 'crimson.*' --out raygent.key
export SOL_AGENT_KEY=$PWD/raygent.key       # in the agent's environment
sol do crimson.run --project demo --study resonance --wait 20 --json
```

These commands were tested with an agent key. Raygent itself was not run against
Crimson. Deletions ask in Sol's Inbox (`sol inbox`); runs of code ask in
Crimson.

### With a token

```sh
crimson token add raygent          # prints the token once
crimson token list
crimson token revoke raygent
```

Give it to the agent as `CRIMSON_TOKEN`. `crimson` then acts as that agent, with
or without a running server:

```sh
export CRIMSON_TOKEN=crm_...
crimson do run --project demo --study resonance --wait 20 --full false
crimson do approval --id ap-...    # has the owner decided?
```

`crimson do` exits with 3 when a call waits for approval. `CRIMSON_AGENT=name`
without a token works only while no server is running.

The owner decides on the Approvals page, or with:

```sh
crimson do approvals --status pending
crimson do approve --id ap-...     # or: deny
```

Over HTTP, send `Authorization: Bearer TOKEN` ([API.md](API.md)).

### MCP

The command is `crimson mcp`. Most clients take a configuration like this:

```json
{
  "mcpServers": {
    "crimson": {
      "command": "crimson",
      "args": ["mcp"],
      "env": { "CRIMSON_TOKEN": "crm_..." }
    }
  }
}
```

The bridge was tested with protocol messages on its standard input, not with a
particular client.

- Give each client its own token. Without `CRIMSON_TOKEN`, each start of the
  bridge makes a new token named `mcp` (or `--agent NAME`) and the previous one
  stops working, so a second client disconnects the first.
- Start `crimson serve` or `crimson app` first. Without a server, jobs run
  inside the bridge and are interrupted when the client closes it.

### Skills

`skills/` holds eleven instruction folders in the Agent Skills format, one per
area. Copy the ones you need to the place where your agent looks for skills.

## Solvers

Crimson itself needs none. Without any solver you can still edit projects, run
`physics.mass-spring`, and read KiCad, netlist, STL and FMU files. Crimson never
installs or downloads a solver. `crimson doctor` lists what it found, and the
Tools page shows the same.

Package names in the Ubuntu column were checked against Ubuntu 24.04's archive
with `apt-cache`. Names in the conda-forge column were checked with
`micromamba search`. **Arch names are unverified**: they come from the upstream
or Arch pages, and were not installed.

| Domain | Ubuntu 24.04 | conda-forge | Arch (unverified) |
| --- | --- | --- | --- |
| Mathematics, signals, physics, data | `python3-numpy python3-scipy` | | `python-numpy python-scipy` |
| Symbolic math | `python3-sympy python3-mpmath`, optional `maxima` | | `python-sympy python-mpmath maxima` |
| Plots from Python scripts | `python3-matplotlib` | | `python-matplotlib` |
| Octave scripts | `octave gnuplot-nox`, optional `octave-control octave-signal` | | `octave gnuplot` |
| Julia scripts | no package | `julia` | `julia` |
| Electronics | `ngspice` | | `ngspice` |
| KiCad rule checks | no: `kicad` is version 7, and 8 is needed | | `kicad` |
| CAD | `openscad`; no FreeCAD package | `freecad` | `freecad openscad` |
| Finite elements | `gmsh calculix-ccx` | | `gmsh`; `calculix-ccx` from the AUR |
| Fluid dynamics | `openfoam` (1912, with a [known fault](domains/cfd.md#versions)) | `openfoam` (2412, recommended) | `openfoam-com` from the AUR |
| AVR firmware | `gcc-avr avr-libc binutils-avr simavr libsimavr-dev gcc avrdude` | | `avr-gcc avr-libc avr-binutils gcc avrdude`; `simavr` from the AUR |
| Arduino sketches | `arduino-core-avr arduino-ctags`, and [Arduino CLI](https://docs.arduino.cc/arduino-cli/installation/) | | `arduino-cli` |
| Modelica, FMUs | no package | `openmodelica` and `fmpy` | |
| C and C++ | `build-essential cmake`, `clangd` for the editor | | `base-devel cmake clang` |
| Python tests and editor | `python3-pytest python3-pylsp python3-pyflakes` | | `python-pytest python-lsp-server python-pyflakes` |
| Go | from go.dev; `gopls` for the editor | | `go gopls` |
| Rust | `cargo rustc`; rust-analyzer through rustup | | `rust rust-analyzer` |
| Git | `git` | | `git` |

For a first look at most of the examples:

```sh
sudo apt install python3-numpy python3-scipy python3-sympy ngspice gmsh calculix-ccx
```

### Modules

A module is a folder with a `bin` folder in it. Crimson looks on PATH, then in
each module folder, in this order:

1. the folders in `CRIMSON_MODULES`, separated by `:`
2. `~/.local/share/crimson/modules`
3. `/opt/crimson-modules`

Each holds one sub-folder per module. With
[micromamba](https://mamba.readthedocs.io/en/latest/installation/micromamba-installation.html):

```sh
M=~/.local/share/crimson/modules
micromamba create -p $M/freecad  -c conda-forge freecad        # 794 MB download
micromamba create -p $M/julia    -c conda-forge julia          # 280 MB
micromamba create -p $M/omc      -c conda-forge openmodelica   # 870 MB
micromamba create -p $M/openfoam -c conda-forge openfoam       # 251 MB
python3 -m venv $M/systems && $M/systems/bin/pip install fmpy
```

The environments on the test machine were made this way, in `/opt/crimson-modules`
and another folder; the commands above were checked with `--dry-run`, which also
gave the sizes on 31 December 2026. `python3 -m venv` needs `python3-venv` on
Ubuntu.

Do not put single solvers in `~/bin` or `~/.local/bin`
([why](SECURITY.md#known-gaps)).

### Choosing another copy

These variables name one executable, and then no other place is searched:
`CRIMSON_PYTHON`, `CRIMSON_OCTAVE`, `CRIMSON_JULIA`, `CRIMSON_MAXIMA`,
`NGSPICE_PATH`, `KICAD_CLI_PATH`, `CRIMSON_FREECADCMD`, `CRIMSON_OPENSCAD`,
`CRIMSON_GMSH`, `CRIMSON_CCX`, `CRIMSON_OPENFOAM` (its `blockMesh`) and
`CRIMSON_OMC`. A running server needs a restart to see a changed variable, and
up to five minutes, or a refresh of the Tools page, to see a new install.

Python is chosen per operation: the first interpreter that can import the
modules the operation needs.

## Files, settings and removal

| Path | What |
| --- | --- |
| `~/Crimson` (`CRIMSON_PROJECTS`) | New projects. Folders with a `crimson.json` in it are listed by themselves |
| `~/.local/state/crimson` (`CRIMSON_HOME`, or `$XDG_STATE_HOME/crimson`) | Owner secret, tokens, approvals, settings, activity, terminal homes |
| `~/.local/share/crimson/modules` | Solver modules you installed |

Settings are changed by the owner and apply after a restart, except
`remote_terminal`:

```sh
crimson do settings
crimson do save_settings --concurrency 2 --sandbox required
```

The owner can change the same three settings on the Tools page. `crimson
licenses` prints Crimson's licence and the third-party notices built into the
binary.

To remove Crimson, run `crimson stop`, delete the binary and the state folder,
and, under Sol, `sol app remove crimson`. Your projects stay.
