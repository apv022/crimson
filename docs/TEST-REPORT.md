# Test report

1 January 2027, run on `workbench/suite` before it was merged into `master`.

**All of this ran on one cloud machine** (Ubuntu 24.04, x86-64, 4 virtual
cores, no GPU, as root, display through Xvfb) or in containers on it. Nothing
was tried on a real desktop, a real phone or real hardware.

## Reproduce

```sh
go build ./... && go vet ./... && go test ./...   # tests skip solvers that are absent
make build desktop sol-app
python3 scripts/run_examples.py                   # every example study
python3 scripts/bench_window.py --app new="$PWD/dist/crimson-desktop app"
```

## Results

| Check | Result |
| --- | --- |
| `go test ./...`, 36 packages | pass, with the solvers below installed |
| `go vet ./...` | clean |
| Example studies, 10 projects, from an empty folder | 46 ran, 0 failed, 0 skipped |
| Same studies repeated 3 to 8 times with 4 jobs at once | identical numbers, after the CalculiX fix below |
| Accessibility scan of the interface (axe, WCAG A and AA) | no issues found |

Tests drive the installed solvers, not recorded output. Tools: ngspice,
CalculiX 2.21, Gmsh 4.12.1, OpenFOAM 1912 and 2412, FreeCAD 26.3, OpenSCAD
2021.01, OpenModelica 1.28.0, FMPy 0.3.32, NumPy and SciPy, SymPy, Octave,
Julia, Maxima, avr-gcc with simavr, Arduino CLI, Go, GCC, CMake, Cargo,
clangd, pylsp, gopls, rust-analyzer.

## Through real entry points

| What | How | Result |
| --- | --- | --- |
| Sol app | A fresh Sol 0.3.43 node on loopback: install, `sol do`, an agent key, delete approved in Sol's Inbox, agent code approved on the proxied page | pass |
| Raygent | Raygent's own `sol_find` and `sol_do` tools against that node, in a scratch copy | pass |
| MCP | Protocol messages over stdio | pass; no real MCP client was used |
| CLI | Create, run, sweep, optimise, pause, resume, rerun, export, report, migrate | pass |
| Headless server | Sign-in, refused hosts and origins, tokens and revocation, terminal refused to other devices | pass |
| Interface | Headless Chromium at desktop and 390 px widths; WebKitGTK window | pass |
| Reconnect | Server stopped and restarted under an open page | says it is reconnecting, recovers, shows new runs |
| Arch Linux | `archlinux:base` container: headless binary, server, missing-tool messages | pass; **no solver was run on Arch**, the package mirrors were blocked |

## Failures provoked on purpose

Cancel; `kill -9` of the server during a run (the solver dies with it, the run
is marked interrupted, the log survives, retry works); clean stop; broken
netlist; broken study file; a path outside the project; a missing solver; a
project path with spaces (OpenFOAM); hostile names, files and solver output;
links planted by a program in its run folder; an agent changing a study after
asking to run it.

The prototype's project format was migrated in a test: no existing file
changed, the added studies ran, and a second migration added nothing.

## Found and fixed during testing

- CalculiX with several threads sometimes returned wrong forces and exited
  successfully: 15 % short of the load in 1 of 40 bracket runs, and 121 % off
  in a cantilever run. It now uses one thread and fails unbalanced solutions.
- A security review found one critical and several serious problems, among them
  untrusted Python being imported outside the sandbox from the folder Crimson
  was started in, two escapes through planted links, and approvals that did not
  cover what was later run. Each is fixed with a test, except where a test was
  not practical. Remaining limits are in [SECURITY.md](SECURITY.md#known-gaps).
- A numerical review found about 18 ways a wrong or missing number could pass
  quietly (unit parsing, missed peaks and pulses, false roots, loop margins).
- Later: the sign-in cookie reached every local port; CPU and memory figures of
  sandboxed runs read near zero; a second MCP client disconnected the first;
  the interface was sent whole on every visit.

One tolerance was raised: the cavity's `ghia_v_max` at Re 1000, from 1.5 % to
2 %, because Ghia's 1982 table is itself that far from finer solutions. The
reasoning is in the example's README.

## The simulation lab

Added later on 1 January 2027, on the same kind of cloud machine, now with MuJoCo
4.2.0, Gmsh, CalculiX and the other solvers reinstalled.

| Check | Result |
| --- | --- |
| `go test ./...`, 39 packages, and `go vet` | pass |
| Example studies, 14 projects, from an empty folder | 88 ran, 0 failed, 0 skipped |
| `scripts/verify/second_engine.py`: Drake 1.60.0 and own integrators | 49 comparisons within their bounds ([details](verification/simulation.md)) |
| `scripts/verify/byhand.py`: reference values derived again | 53 of 54 agreed; the wrong one is corrected |
| `scripts/verify/bites.py`: physics broken on purpose | 32 of 32 changes noticed, 30 by a study |
| `scripts/verify/hostile.py` | 91 of 91 cases refused or bounded, after four fixes |
| `scripts/ui_check.py`: the 3-D pages in headless Chromium against real runs | 147 of 147 checks |
| `scripts/sol_check.py`: two Sol nodes on loopback, without Tor | pass: a job started from the second node went on while that node was dead, and its samples and result were read afterwards; the live plot moved at phone width |
| `scripts/raygent_check.py`: the real Raygent through Sol | pass, **with a scripted model**: it does not show what a real model would choose |
| Fuzzing of six readers, a minute each | nothing found |

Playback in software rendering on the shared machine: 33 ms between pictures at
1440 x 900, 95 % below 50 ms.

Not tested: a real robot or motor; a real phone, the owner's Anchor, Tor; a real
graphics card and the WebKitGTK window for the 3-D view; Raygent with a real
model; another processor, where the last digits may differ; lidar and depth
pictures, and the estimator's equations, by independent means.

## Not tested

- A real Linux desktop, GPU, Wayland or window manager.
- A real phone, a second Sol device, Tor, Firefox, Safari, screen readers.
- Raygent with a model. Only its tools were driven.
- Real serial ports, AVR boards or flashing. A pseudo-terminal and a simulated
  bootloader stood in.
- KiCad ERC and DRC against KiCad 8 or newer; the parsers were checked on demo
  boards from KiCad 7.
- The Modelica Standard Library (its host was blocked), Julia plotting, the
  systemd unit, SSH forwarding, macOS.
- Reference values taken from NIST and from Marchi's and Ghia's cavity tables
  could not be checked against the originals here. They agree with independent
  recomputation.
