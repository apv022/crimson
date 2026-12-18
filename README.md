# Crimson

Crimson is a local-first engineering workbench. One small Go program serves the
workbench to your browser on 127.0.0.1. You open a project folder, edit a
script, a spring scene or a circuit, run it, compare runs on one plot and
export the data. No account, no CDN, no telemetry.

## Start

```sh
make                                   # builds dist/crimson
./dist/crimson example ~/crimson-tour  # copies the example project and opens it
```

After that, `crimson ~/crimson-tour` (or `crimson` inside the folder) opens it
again. `crimson new <folder>` starts an empty project, and `crimson` on its own
opens the home screen with your recent projects.

Flags go before the folder: `-port 7800` picks a fixed port, `-no-browser`
prints the address instead of opening it, `-version` prints the version. The
address carries a one-time token, so only that browser session, on loopback,
can use the server.

## Build

Go 1.22 or newer. Everything the workbench needs (HTML, CSS, JS, the Python
helpers, the example project) is embedded in the binary.

```sh
make            # dist/crimson for this machine
make linux      # dist/crimson-linux-amd64, static
make test       # go vet and go test
```

## Workflow

Project, Edit, Run, Compare, Export. The left side is the project tree and the
run history. The middle is one focused editor. The right side is the plot with
Output, Variables and Details tabs. Every run of every tool lands in the same
history, so a Python result and an ngspice waveform can share one plot.

1. **Python script.** Runs Python on the file. Output streams into the Output
   tab, top-level numbers and arrays show in Variables, and
   `crimson.plot(x, y, label=..., unit=...)` in the script adds a curve.
2. **Mass-spring scene.** Edit masses, springs, dampers and a drive force,
   run it, scrub the animation, and press Sweep to run one parameter over a
   range. The runs overlay with one colour each.
3. **RC circuit.** Edit the components in a table with a live schematic, run
   ngspice, sweep a component value, compare waveforms and export CSV.

Keys: Ctrl+S saves, Ctrl+Enter runs, Ctrl+Shift+Enter sweeps, Ctrl+. cancels.

## Solvers

Solvers are separate programs. Crimson finds them, says plainly when one is
missing, and keeps working with what it has. The dots in the top right show
what it found.

| Solver   | Used for                   | Needed?                        | Override         |
|----------|----------------------------|--------------------------------|------------------|
| Python 3 | scripts                    | for scripts                    | `CRIMSON_PYTHON` |
| SciPy    | DOP853 option for scenes   | no, scenes default to built-in RK4 |              |
| ngspice  | circuits                   | for circuits                   | `NGSPICE_PATH`   |

On Debian or Ubuntu: `sudo apt install python3 python3-scipy ngspice`.
Cancel stops the solver's whole process group.

## Projects

A project is a plain folder. `crimson.json` names it; the rest is yours.

```
my-project/
  crimson.json            {"format": "crimson-project/1", "name": "..."}
  scripts/  *.py
  scenes/   *.scene.json
  circuits/ *.crimson-circuit.json, *.cir / *.sp netlists
  data/     inputs
  exports/  CSV files Crimson writes
  runs/<id>/run.json      one folder per run, plus output.log
```

Opening a project never runs anything in it. Scripts run only when you press
Run. Files are edited only inside the project folder, never through `..` or
symlinks.

## Projects from the old prototype

Open the folder as usual. Crimson reads it without writing anything, shows its
old runs (`runs/*/run.json`) in the history, opens `.cir` netlists and offers
to convert them to Crimson circuits. The banner's Make project button adds
`crimson.json` when you want to adopt the folder. Old 2D physics scenes open
as JSON text; the planar-body solver was not carried over.

The Electron and React prototype is kept on `main` at commit `cf604ce`. Its
docs are in `docs/prototype/`, and the product plan is in `crimson-plan.md`.

## Not here yet

CAD, FEM, the experiment lab and extra kernels are deferred rather than shipped
as empty tabs.
