# Code map

Use this as the short navigation index. Most implementation files are kept to one
UI panel or one backend responsibility; `App.tsx` and `electron/main.cjs` are
coordinators rather than feature implementations.

## Frontend: `renderer/src/`

- `App.tsx` — shared React shell, dock layout coordination, command palette,
  active tool, run history, settings state, and panel factory.
- `app/tools.ts` — tool IDs, labels, icons, and navigation hints.
- `app/layout.ts` — default FlexLayout tree and persisted-layout loading.
- `app/settings.ts` — settings type, defaults, and local-storage loading.
- `types.ts` — shared UI callback types.
- `panels/` — one implementation per tool: `ScriptPanel`, `PhysicsPanel`,
  `CircuitPanel`, `PlotPanel`, `ExperimentPanel`, and `PlanningPanel`.
- `components/` — shared shell panels and controls: Project, Inspector, Console,
  Timeline, Settings dialog, and NumericField.
- `circuit.ts` — circuit model, SPICE scalar parsing, and supported circuit import.
- `global.d.ts` — renderer IPC and run/signal type declarations.
- `styles.css` — shared visual design and panel styles.
- `main.tsx` — React entry point and global styles/fonts.

Panels receive callbacks and data as props. `App.tsx` owns cross-panel state; tool
panels should not call Electron directly except through the typed `window.crimson`
bridge.

## Electron: `electron/`

- `main.cjs` — BrowserWindow setup, lifecycle, diagnostics, and service wiring.
- `preload.cjs` — context-isolated `window.crimson` API.
- `register-ipc.cjs` — IPC channel registration and project selection.
- `services/projects.cjs` — standard project-folder creation.
- `services/run-service.cjs` — simulation dispatch, circuit routing, run
  persistence, and circuit save dialog.
- `services/mechanics-solver.cjs` — dedicated Python/SciPy child-process adapter.
- `services/python-kernel.cjs` — persistent Python process, request queue,
  protocol framing, restart, and shutdown.
- `spice.cjs` — circuit validation, netlist generation, ngspice process handling,
  and result parsing.
- `dev.cjs`, `launch.cjs` — development startup and Electron launch flags.

IPC is the frontend/backend contract. Keep channel names and request/result
shapes aligned with `renderer/src/global.d.ts` and `docs/ARCHITECTURE.md`.

## Simulation runtimes

- `electron/services/mechanics-solver.cjs` — starts a dedicated Python solver
  process using the project or app `.venv` (or `CRIMSON_PYTHON`).
- `electron/services/run-service.cjs` — dispatches physics, mechanics, and
  experiment requests to the Python solver; persists normalized results.
- `kernels/mechanics_solver.py` — SciPy `solve_ivp` projectile and independent
  planar rigid-body models, plus the legacy sweep adapter.
- `engine/experiment.cpp` and `engine/simulation.hpp` — retained legacy C++
  Experiment sources; intentionally dormant, unrouted, and excluded from build.
- `kernels/python_kernel.py` — Python line protocol and persistent execution
  namespace; arbitrary user code is not sandboxed.

## Tests and reference material

- `tests/` — Python solver regressions, UI interaction, run service, Python
  kernel, and ngspice circuit behavior. Physics tests do not build C++.
- `docs/ARCHITECTURE.md` — process boundaries, IPC and data contracts.
- `docs/FEATURES.md` — implemented behavior and known limitations.
- `wireframe/` — JSON maps consumed by the Planning Canvas.
- `crimson-plan.md` — long-term product vision, not a statement of current
  implementation.
