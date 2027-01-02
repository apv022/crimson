# Working on Crimson (for any agent or person)

Crimson is a local-first engineering workbench: one Go core, one command
model, one web UI, used as a desktop app, a headless server, a Sol app, a CLI
and an MCP bridge. Read HANDOFF.md for where the work stands.

## Rules

- Commit as `apv022 <200345005+apv022@users.noreply.github.com>`. No AI
  co-author or attribution lines.
- Work on the default branch (`master`) in small commits that build and pass
  their tests; the owner asked for this on 1 January 2027. Pull before pushing.
  Never publish a release or deploy to a real server without the owner's
  approval.
- AGPL-3.0. Only add dependencies with compatible licenses, pinned, and only
  when they earn their place.
- No placeholder solvers or made-up plots. A feature exists when a test runs
  the real tool through the real entry point.
- Imported files and solver output are untrusted. A `safe` operation must
  never execute code from a project file.
- Agents use `sol do crimson.*`: give every action a typed schema; do not add a
  CLI command per action. Say what it needs (`Level`, `Owner`, `Risk`, `Asks`,
  `Change`; docs/ARCHITECTURE.md), call a project `project`, pass what it overwrites
  through `keep`, and write docs/AGENT-ACCESS.md again (its first lines say how).
- Keep HANDOFF.md current and push it with every finished step.

## Layout

| Path | What it is |
| --- | --- |
| cmd/crimson | The one binary: CLI, server, Sol app, MCP bridge, window |
| internal/actions | The command model: typed actions, approvals |
| internal/op | Operations (solver adapters): schema, results, execution |
| internal/adapters/DOMAIN | The adapters, with their tests |
| internal/jobs | Durable runs, provenance, sweeps, chained stages, telemetry, cancel, recovery |
| internal/sandbox | Process isolation: bubblewrap, or Landlock and seccomp started by Crimson itself; limits; the self-test |
| internal/packs | Solver packs: unpack, check, find (docs/PACKS.md) |
| packaging | The recipe, lock and builder of the packs, and the installer |
| internal/tools, proc, safepath | Solver discovery, process checks, safe paths |
| internal/workspace | Projects, agent tokens, approval queue, activity |
| internal/project, study, checks, units, schema | The project format |
| internal/server, solapp, mcp, desktop | HTTP and events, Sol app mode, MCP, GTK window |
| internal/kernel, pty, terminal, lsp | Notebooks, terminal, language servers |
| internal/report, events, webio, jsonx, langkit | Reports and shared helpers |
| web | The interface (no build step), vendored ui-kit |
| internal/model, internal/adapters/lab | Robot model readers, experiment files and their checks (docs/LAB.md) |
| internal/adapters/robotics | The MuJoCo runtime and its controllers |
| examples | Example projects; every study has checks |
| skills | Agent skills, one folder per domain |
| docs | Documentation; docs/ADAPTERS.md before writing an adapter |

## Commands

```sh
go build ./... && go vet ./... && go test ./...
make build desktop sol-app                 # headless, window, Sol app folder
python3 scripts/run_examples.py            # every example study, real solvers
dist/crimson capabilities --json | go run ./scripts/captable docs/CAPABILITIES.md
python3 scripts/ui_check.py OUT            # the 3-D pages against real runs, in a browser
python3 scripts/agents_check.py OUT        # the Agents, Approvals and study pages with a real agent token
python3 scripts/sol_check.py --help        # two Sol nodes; raygent_check.py adds Raygent
ls scripts/verify                          # second engine, benchmarks, hostile files
```
