# Handoff

The workbench is on `master`, merged on 1 January 2027 at the owner's word. It
was built on `workbench/suite`, which started from `rewrite/go-workbench` with
the AGPL license from `master` merged in. Nothing is released or deployed, and
there is no CI: run the commands in AGENTS.md before pushing.

The earlier Electron app is no longer in the tree. Its last version is commit
`18c84f3`.

## The brief, in short

Turn the Crimson prototype into a local-first, agent-native engineering
workbench: Go core; small web UI; native Linux window with the system webview
(no Electron or bundled Chromium); headless server with the same API and UI;
CLI, Sol app and Raygent use one command model. Real solvers for math,
signals and control, physics, CAD, electronics, FEM, CFD, robotics and
systems, programming, embedded and data analysis, as optional installs.
Portable project folders, durable jobs with full provenance, approvals for
risky agent actions, first-party agent skills, checked example projects, docs
with capability matrix, security model, SBOM, measured benchmarks,
screenshots and a test report. No deploy to the owner's Anchor and no release
without the owner's approval.

## Where it stands

The brief is built. What was run, and what was not, is in
[docs/TEST-REPORT.md](docs/TEST-REPORT.md); measurements are in
[docs/BENCHMARKS.md](docs/BENCHMARKS.md); supported operations per domain are
in [docs/CAPABILITIES.md](docs/CAPABILITIES.md).

## Things that look odd and are on purpose

- CalculiX runs on one thread. Of 40 runs of the bracket with three threads,
  one returned 169 N for a 200 N load and exited 0; 40 of 40 agreed on one
  thread. A solution whose reactions miss the loads by more than 2 % fails.
- The sandbox runs `/bin/sh` as process one. Without it bubblewrap loses the
  program's CPU time and memory figures.
- No session cookie. A browser sends cookies to every port on 127.0.0.1.
- Agents get a short run result (`RunBrief`). Raygent clips long results.
- OpenFOAM runs in a temporary folder when the project path has spaces.

## Next, most useful first

1. Try it on a real Linux desktop (GPU, Wayland), on the Pixel through Sol,
   and on a real serial or AVR board. None of these has been tried.
2. Test KiCad ERC and DRC against a real KiCad 8 or newer.
3. Try Arch.
4. Give approved kernel code the files as they were reviewed.
5. Bring over the planning canvas from the prototype, if it is wanted.
6. Limits on processes and disk for jobs; signed run records.
