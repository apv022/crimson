# Handoff

Branch `workbench/suite`. It starts from `rewrite/go-workbench` with `master`
(the AGPL license) merged in. Nothing is released or deployed.

## The brief, in short

Turn the Crimson prototype into a local-first, agent-native engineering
workbench: Go core; small web UI; native Linux window with the system webview
(no Electron or bundled Chromium); headless server with the same API and UI;
CLI, Sol app and Raygent use one command model. Real solvers for math,
signals and control, physics, CAD, electronics, FEM, CFD, robotics and
systems, programming, embedded and data analysis, as optional installs.
Portable project folders, durable jobs with full provenance, approvals for
risky agent actions, first-party agent skills, seven checked example
projects (linear system, oscillator, RLC, CAD bracket, cantilever FEM with
mesh convergence, lid-driven cavity CFD, simulated serial device), docs with
capability matrix, security model, SBOM, measured benchmarks, screenshots and
a test report.

## Done

- Research of the solver tools and a measured shell comparison (Electron,
  Wails, Tauri, own WebKitGTK window). Choice: own small cgo GTK3 and
  WebKitGTK 4.1 window, plus a static headless build.
- Core packages with tests: units, schema, sandbox, tools, op, project,
  study, checks, events, jobs, workspace, actions, report.
- Independent numerical check of every example and adapter (units, sweeps,
  searches, numerics, signals, physics, circuits, FEM, CFD, Modelica), with the
  quiet errors it found fixed and tested. CalculiX must stay on one thread: of
  40 runs of the bracket with three threads, one returned 169 N for a 200 N
  load and exited 0; 40 of 40 agreed on one thread.

## Next

1. internal/server (HTTP and events), internal/solapp, internal/mcp,
   cmd/crimson, internal/desktop.
2. Solver adapters in internal/adapters/<domain>, each with an example in
   examples/, a skill in skills/ and notes in docs/domains/.
3. Web UI in web/.
4. Docs, benchmarks, test report.
