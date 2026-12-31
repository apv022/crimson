# Working on Crimson (for any agent or person)

Crimson is a local-first engineering workbench: one Go core, one command
model, one web UI, used as a desktop app, a headless server, a Sol app, a CLI
and an MCP bridge. Read HANDOFF.md for where the work stands.

## Rules

- Commit as `apv022 <200345005+apv022@users.noreply.github.com>`. No AI
  co-author or attribution lines.
- Work on a branch. Never publish a release or deploy to a real server without
  the owner's approval.
- AGPL-3.0. Only add dependencies with compatible licenses, pinned, and only
  when they earn their place.
- No placeholder solvers or made-up plots. A feature exists when a test runs
  the real tool through the real entry point.
- Imported files and solver output are untrusted. A `safe` operation must
  never execute code from a project file.
- Keep HANDOFF.md current and push it with every finished step.

## Layout

| Path | What it is |
| --- | --- |
| internal/actions | The command model: typed actions, approvals |
| internal/op | Operations (solver adapters): schema, results, execution |
| internal/jobs | Durable runs, provenance, sweeps, cancel, recovery |
| internal/sandbox | bubblewrap and prlimit process isolation |
| internal/tools | Solver discovery and versions |
| internal/workspace | Projects, agent tokens, approval queue, activity |
| internal/project, study, checks, units, schema | The project format |

## Commands

```sh
go build ./... && go test ./...
```
