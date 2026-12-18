# Current feature inventory

“Implemented” means a code path exists; it is not a claim that the workflow has
been visually accepted. The app should be tested one prompt/action at a time.

## Shell

- Electron desktop window, forced to X11; starts windowed and caps initial size
  to the display work area.
- FlexLayout workspace: Project left, tool tabs center, Inspector right,
  Console/Timeline bottom. Drag/split and layout persistence are supported.
- Panel maximize is disabled. F11 toggles app fullscreen; Escape exits it; a
  toolbar button exposes the same toggle.
- Command palette via Ctrl+Shift+P; Settings via Ctrl+,/gear.
- Settings persist dark/light theme, accent, font size and panel layout.
- Project picker creates standard folders. Project tree currently lists fixed
  folder names; it does not scan or edit project files.
- Inspector currently shows generic active-tool text and SI labels only.
- Console displays app logs/Python output; it is not an interactive shell.
- Timeline currently displays latest title/sample count; its slider does not
  scrub a run.

## Six app areas

| Area | Current behavior | Important limits |
|---|---|---|
| Python IDE | CodeMirror source editor; persistent Python namespace; expression/statement execution; captured stdout and traceback in Console. | No variables panel, interrupt, script file save/open, plot bridge or sandbox. |
| 2D Physics | SciPy projectile and planar free-rigid-body solvers; add/select/drag scene bodies, edit orientation and physical inputs, configure forces/torques, emit signals and save run JSON. | Bodies move independently; no collision/contact, joints, constraints, or animated result. |
| Circuit Studio | Editable R/L/C/V component list with node names; add/remove passives; edit values/nodes; import a supported `.cir` or native JSON; export `.cir` or JSON; run transient through ngspice subprocess; results plot/save as run JSON. | Supports two-terminal R/L/C/V and transient analysis only. Import is a subset, source waveforms normalize to DC/step, no model cards, diodes, AC/DC sweeps, hierarchy, or Qucs/LTspice parity. |
| Plot/Signal Viewer | ECharts plots the signals from the latest run. | No CSV import, run history browser, cross-run overlay, export, or signal selection. |
| Experiment Lab | Uniform launch-speed sweep; fixed angle/gravity/time grid; apogee threshold pass/fail. | No random Monte Carlo or arbitrary model/parameter selection. |
| Planning Canvas | Read-only ECharts graph of `crimson-overview.json`; click node to read note; pan/zoom/drag view. | No JSON edit/save or child-map navigation. |

## X11 freeze/crash report

- User has reported the cursor/UI freezing around the top ribbon/Settings and
  having to close the window with Win+Q.
- A supplied host coredump records Electron `SIGTRAP` (signal 5), but its core
  is not mounted into the container and the supplied stack is unsymbolized.
- Other session logs show `Electron window closed normally`, without
  `unresponsive` or `render-process-gone` messages; those do not explain the
  SIGTRAP.
- Mitigations in code: force X11; remove modal backdrop blur; stabilize
  FlexLayout factory; disable dock maximize; cap window dimensions; add F11/Esc
  fullscreen exit; persist diagnostics for the next repro.
- D-Bus socket errors in the dev log are expected in this container. If Settings
  still hangs, reproduce that exact action and inspect `logs/electron.log`.

## Not implemented

Julia/Octave/shell/C++/Rust user kernels; generic 2D physics engine; arbitrary
SPICE circuit editor; CAD/FEM; object-aware inspector; variable browser;
interactive timeline; CSV import; MC sampling; editable Planning Canvas.
