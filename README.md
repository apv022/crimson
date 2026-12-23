# Crimson

Crimson is a local-first engineering workbench prototype. Its current desktop
shell is Electron + React/TypeScript; physics and experiment requests run in a
dedicated Python/SciPy process, and circuit simulations use ngspice as a child
process. The Script IDE uses a separate persistent Python subprocess. This is an
early prototype, not yet the complete product vision in
[`crimson-plan.md`](crimson-plan.md).

## Run

Prerequisites on Ubuntu: Node/npm, Python 3 with SciPy for mechanics/projectile
runs, `ngspice` for circuit simulations, and Electron's Linux GTK/NSS/audio
runtime libraries.
`npm install` also rebuilds the native `node-pty` module for the installed Electron ABI.

```sh
npm install
npm run dev       # starts Vite and launches Electron
npm run app:dev   # reopen Electron against an already-running Vite server
npm run build     # TypeScript check and production renderer build
npm test          # UI, SciPy simulation, run-service, and circuit tests (no C++ engine build)
```

The launcher explicitly selects X11 for this container's forwarded display.
The Electron window starts windowed. F11 toggles fullscreen; Escape exits it.
Dock-panel maximize is disabled. `npm run dev` reuses a Vite server already on
port 5173; closing Electron leaves Vite available for `npm run app:dev`.

## Current tools

1. **Python IDE** — CodeMirror Python editor; executes code in a persistent
   local Python namespace and reports stdout/errors in Console.
2. **2D Physics** — editable planar-body scene and legacy projectile mode using SciPy `solve_ivp`.
3. **Circuit Studio** — editable R/L/C/V node graph, SPICE `.cir` and native
   JSON import/export, transient analysis through ngspice. It is not full
   Qucs/LTspice parity; see the feature matrix for current limits.
4. **Plot / Signal Viewer** — ECharts plots the signals from the latest run.
5. **Experiment Lab** — launch-speed grid sweep with an apogee threshold check.
6. **Planning Canvas** — read-only visualization of the overview wireframe.

The shell provides a dockable project/tool layout, Inspector, Console, Timeline,
an interactive Terminal, command palette (`Ctrl+Shift+P`), and local
appearance/layout preferences. The Terminal starts a persistent shell in the
selected project directory. See
[`docs/FEATURES.md`](docs/FEATURES.md) for exact implemented behavior and
known gaps; [`docs/CODEMAP.md`](docs/CODEMAP.md) maps code units and their
inputs/outputs; [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) describes
process and data flow. Wireframe indexes are in [`wireframe/README.md`](wireframe/README.md).

## Source layout

- `renderer/src/app/`, `panels/`, and `components/` separate shell coordination,
  tool-specific UI, and reusable UI pieces.
- `electron/services/` contains project, run, and Python-kernel services;
  `electron/register-ipc.cjs` connects them to the renderer bridge.
- `kernels/mechanics_solver.py` runs projectile, planar-body, and sweep models
  through SciPy in a dedicated process. `engine/experiment.cpp` is dormant
  legacy source and is not built or routed.
- `tests/` exercises the runtime contracts and circuit integration.

## Safety and scope

Python scripts and Terminal shell commands execute with the user's local
permissions and are not sandboxed. Terminal commands can access and modify files
and processes available to the local user. Julia, Octave, and C++/Rust user
kernels are not integrated yet. User reports of X11/UI freezes are being tracked; see the diagnostics and known-issue
notes in the architecture/feature docs. No GitHub remote is configured; the
local repository is initialized on `main`, and the separate `website/` tree is
intentionally ignored.

## License

Crimson is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0).
