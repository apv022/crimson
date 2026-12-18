# Architecture (as implemented)

Crimson is a single Electron desktop process with a React renderer and two
runtime boundaries. This document describes the current prototype, not all of
the future plan in `crimson-plan.md`.

```text
React renderer (FlexLayout + tool panels)
  └─ context-isolated preload API
        └─ Electron main process
              ├─ one Python/SciPy child per physics/mechanics/experiment request
              ├─ one ngspice child per circuit transient
              └─ one persistent Python kernel for Script IDE cells
```

Implementation is divided by responsibility: renderer panels live in
`renderer/src/panels/`, shared shell pieces in `renderer/src/components/`, and
Electron IPC delegates to `electron/services/`. Physics and experiment
calculations use a dedicated SciPy subprocess; the C++ Experiment source is
retained but dormant and unrouted. See [`CODEMAP.md`](CODEMAP.md) for file-level
navigation.

The renderer has `contextIsolation: true`, `nodeIntegration: false`, and
`sandbox: true`. Filesystem access, folder picking, and child processes stay in
the main process. The simulation and user-kernel Python runtimes do not share
live in-memory objects; results cross boundaries as JSON and numeric signal
arrays.

## IPC channels

| Name | Request | Result/effect |
|---|---|---|
| `crimson:run` | `{tool,params}` | Whitelist dispatch to SciPy solver or ngspice; assigns a unique run ID; persists successful response under `runs/<id>/run.json`; returns it to UI. |
| `crimson:save-circuit` | Circuit model plus `format: "spice" | "json"` | Native save dialog; validates model and writes generated netlist or schematic JSON under `circuits/`. |
| `crimson:python` | Python source string | Queued execution in persistent kernel; returns stdout/error/cwd. |
| `crimson:get-project` | none | Current project root. |
| `crimson:choose-project` | none | Native directory dialog; creates standard folders; restarts Python kernel. |
| `crimson:toggle-fullscreen` | none | Toggles BrowserWindow fullscreen. |
| `crimson:fullscreen` event | boolean | Updates toolbar button state. |
| `crimson:kernel-log` event | string | Forwards Python stderr; current UI does not subscribe to it. |

## Simulation JSON

The Python simulation solver receives one newline-delimited JSON request per
dedicated child process. It is separate from the persistent user Script IDE
kernel. The Electron run service dispatches `physics2d`, `mechanics`, and the
legacy `experiment` request to `kernels/mechanics_solver.py`:

```json
{"tool":"physics2d","params":{"speed":30,"angle":45,"gravity":9.81,"duration":10,"dt":0.02}}
```

Success shape:

```json
{"ok":true,"tool_id":"physics2d","title":"2D projectile","run_id":"…","metadata":{},"signals":[{"label":"x position","unit":"m","time":[0],"values":[0]}]}
```

The main process replaces the solver's temporary ID with a timestamp/random ID
before saving. `SignalSeries` data is plain `time[]`, `values[]`, `label`, and
`unit`. Solver errors return `{ok:false,error}` and exit 1. Missing SciPy errors
include the project-local setup command.

Implemented tools:

- `physics2d`: point projectile with constant gravity, integrated by SciPy
  `solve_ivp`; no drag.
- `mechanics`: independent planar free rigid bodies with translation, rotation,
  gravity, constant forces, and torque; no contact or constraints.
- `experiment`: uniform launch-speed grid; reuses the SciPy projectile model
  and computes apogee pass/fail counts. Legacy C++ Experiment source is retained
  but is dormant and unrouted.

Circuit simulation is separate: Electron validates an R/L/C/V component model,
writes a generated netlist and transient `wrdata` control block under
`$CRIMSON_TMPDIR` (default `/tmp/opencode`), spawns `ngspice -b`, parses its
ASCII table to `SignalSeries`, removes the temporary directory, then persists
the normalized RunResult. SPICE import currently recognizes two-terminal R/L/C/V
lines and `.tran`; export preserves those components but normalizes voltage
sources to DC or a step pulse. It is not a lossless full-dialect parser.

Python time-series output is capped at 100,000 intervals. Successful results
are persisted as JSON; only the latest 20 results are retained in renderer
memory. Reloading clears that UI history but not the files.

## Python process

The main process starts `python3 kernels/python_kernel.py` in the selected
project directory. The kernel reads/returns one JSON message per line and keeps
one `namespace` dict across requests. It compiles code as an expression first
(`eval`, printing non-`None` repr), otherwise as statements (`exec`).
stdout/stderr are captured. Arbitrary Python has the local user's permissions;
this is explicitly not a sandbox.

## Error logging

Structured application errors append as JSON Lines to
`<Electron userData>/logs/errors.jsonl`, a stable per-user location available
before a project is selected. Rotated `.1`–`.3` files keep the active log
bounded. The existing project-scoped `logs/electron.log` remains the
human-readable window and fullscreen diagnostic log. Main-process exceptions,
startup failures, IPC failures, renderer lifecycle/console errors, and renderer
global errors are captured; renderer reports use the narrow
`crimson.reportError` preload bridge. IPC failures record channel context, never
request arguments. Python cell failures record the exception type only, not the
traceback or source. Likely credentials are redacted, message/stack lengths are
capped, and log write failures are best-effort rather than fatal.

`electron/launch.cjs` passes that same directory to Electron as
`CRIMSON_ERROR_LOG_DIR` and tees child stderr to the terminal. Chromium-native
diagnostics and known WebGL/GPU warning lines are added to `errors.jsonl` through
the same rotation and redaction path; arbitrary renderer stderr, shell commands,
and Python source are not copied there. The directory is created at launch even
before the first logged error.

The CAD viewport now waits for a nonzero host size before allocating WebGL, so
FlexLayout's mounted-but-hidden tabs do not create contexts. It caps render
pixel ratio at 1.5, uses low-power/non-antialiased renderer settings, renders on
changes instead of continuously, skips rebuilding unchanged part geometry, and
disposes scene/renderer resources on unmount.

## X11 and fullscreen safety

`electron/launch.cjs` passes `--ozone-platform=x11`. For root-run container
development it also passes `--no-sandbox --disable-gpu` and
`--enable-unsafe-swiftshader` to permit software WebGL. The SwiftShader flag is a
lower-security development-only fallback and is not enabled for normal
launches. The BrowserWindow starts windowed and sized to the display work
area. F11 toggles fullscreen and Escape exits. FlexLayout dock maximization is
disabled. The layout storage key was bumped to `crimson.layout.v2` to discard
older maximized-panel state.

Previously supplied diagnostics include a real Electron `SIGTRAP`; its systemd
core file is on the host and is not mounted in this container, and its supplied
stack had no symbols. Main-process diagnostics append window/fullscreen/renderer
state to `logs/electron.log` (gitignored), including `unresponsive` and
`render-process-gone` events. Missing D-Bus socket warnings are expected in the
container and are not by themselves crash evidence. The supplied run with the
software-WebGL deprecation warning and repeated `GPU stall due to ReadPixels`
ended with a normal window close: it demonstrates GPU stalls, not a proven
crash. It remains uncertain whether those stalls came from the CAD viewport's
prior continuous rendering, the software/driver path, or both.

## Git boundary

The repo is initialized locally on `main`, with no commit or remote. `/website/`
is ignored as requested; `renderer/` is the Electron app UI and remains in the
application repo. `runs/`, build output, and dependencies are ignored.
