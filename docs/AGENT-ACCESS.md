# What agents can reach

Everything a person does in Crimson, and how an agent does the same. The table
of actions is generated, and `cmd/crimson/access_doc_test.go` fails when an
action, a page's call, an HTTP path or a command is missing here. To write the
table again: `CRIMSON_UPDATE_DOCS=1 go test ./cmd/crimson -run TestAccessDoc`.

An agent finds all of this by itself: `actions` lists every action with its
level and whether it asks the owner, and with `name` gives the input schema.
`agents` shows an agent what it may do. [SECURITY.md](SECURITY.md) has the rules.

## Actions

*Level* is what the owner must have given the agent: `read`, `edit`, `run`
(the default) or `code`. *Asks* says when a call waits for the owner: `always`,
or `code`, hardware or the owner's own run. *Web* and *CLI* mark what the page
and the short commands use; `crimson do`, MCP, HTTP and, but for what is
refused, Sol offer every action.

<!-- actions -->
| Action | What it does | Effect | Level | Asks | Web | CLI |
| --- | --- | --- | --- | --- | --- | --- |
| `actions` | The actions of Crimson, or with name the exact input schema of one: nested parts, units and limits. | read | read |  |  |  |
| `activity` | Recent changes and who made them. | read | read |  | yes |  |
| `agent_revoke` | Revoke an agent's tokens at once and drop its waiting requests. What it may do stays set. A Sol agent is revoked in Sol. | destructive | any | always, the owner's decision | yes | yes |
| `agent_set` | Set what an agent or app may do. Left out means unchanged. | write | any | always, the owner's decision | yes |  |
| `agent_token` | Make a token that signs an agent in over HTTP or the command line, in place of the one it had. Sol agents need none. | write | any | always, the owner's decision | yes | yes |
| `agents` | What agents and other apps may do here: level, projects and limits. An agent sees only itself. | read | read |  | yes | yes |
| `approval` | One approval request and, once decided, its outcome. | read | read |  |  |  |
| `approval_withdraw` | Take back a request of your own that still waits for the owner. | write | read |  |  |  |
| `approvals` | Requests waiting for the owner (or all with status "all"). An agent sees its own and those in its projects. | read | read |  | yes |  |
| `approve` | Approve a waiting request. Its files are checked to be unchanged. | write |  | refused: Nobody approves for the owner, and no agent its own request. Poll approval, or take a request back with approval_withdraw. | yes |  |
| `artifact` | Read a file a run produced (text or base64), of any size. offset and limit read a part of it, at most 4 MB; agents get 32 KiB at a time. | read | read |  | yes |  |
| `cancel` | Stop a queued or running job. An agent asks before it stops one that the owner started. | write | run | the owner's own run | yes | yes |
| `capabilities` | Find an operation to run: a simulation, analysis, compiler or measurement. query takes everyday words, domain one area; without them an index of all. | read | read |  | yes | yes |
| `capability` | One operation: the JSON Schema of its input (params of run), its metrics and what it needs. | read | read |  | yes | yes |
| `check_isolation` | Test the isolation of solvers from the inside: a program tries to read and change files outside, use the network and reach other processes. Takes a few seconds. | read | read |  |  |  |
| `compare` | Compare runs: metrics side by side and, when full, matching plots overlaid. | read | read |  | yes |  |
| `delete_file` | Delete a project file or empty folder. | destructive | edit | always | yes |  |
| `delete_run` | Delete a finished run and its files. | destructive | edit | always | yes |  |
| `deny` | Deny a waiting request. | write |  | refused: Nobody approves for the owner, and no agent its own request. Poll approval, or take a request back with approval_withdraw. | yes |  |
| `export` | Export a run into reports/: its plotted data as CSV, or the whole run as a zip. | write | edit |  | yes |  |
| `file_format` | The JSON Schema of a file you write: an experiment (robot, world, motors, sensors, control), a study or the requirements. | read | read |  |  |  |
| `file_history` | Earlier versions of project files that agents replaced or deleted, kept by Crimson outside the project. | read | read |  | yes |  |
| `file_restore` | Put an earlier version of a file back. The present content is kept as a version too. | write | edit |  | yes |  |
| `files` | The project's file tree. | read | read |  | yes |  |
| `get_run` | A run: status, and metrics, checks, warnings, views and files as lines; with provenance when full. | read | read |  | yes | yes |
| `git_commit` | Commit changes (run results are left out unless named). | write | edit |  | yes |  |
| `git_diff` | Uncommitted changes, optionally for one file. | read | read |  | yes |  |
| `git_init` | Start a Git repository in the project. | write | edit |  | yes |  |
| `git_log` | Recent commits. | read | read |  | yes |  |
| `git_status` | The project's branch and changed files. | read | read |  | yes |  |
| `jobs` | Jobs that are queued or running, across projects. | read | read |  | yes | yes |
| `kernel_interrupt` | Stop the running cell. | write | run |  | yes |  |
| `kernel_reset` | Forget a kernel's variables by stopping it. | write | run |  | yes |  |
| `kernel_run` | Run code in the project's persistent kernel. Variables stay between calls. | write | run | code | yes |  |
| `licenses` | The licenses of Crimson and of what is built into it, as text. tools names the licenses of the solvers. | read | read |  |  | yes |
| `migrate` | Adopt an old or plain folder: add crimson.json and studies for old circuits and scenes. Existing files are never changed. | write | edit |  | yes |  |
| `pack_install` | Unpack solver packs from the files that came with Crimson. Only the packs this Crimson was built with are accepted, and nothing is downloaded. | write | run |  | yes |  |
| `pack_remove` | Delete an unpacked solver pack. Studies that need its programs stop working until it is installed again; projects are not touched. | destructive | edit | always | yes |  |
| `pack_verify` | Compare every file of an unpacked pack with its hash and start its programs. Takes some seconds. | read | read |  | yes |  |
| `packs` | The solver packs of this Crimson: what each holds, whether it is unpacked, and the progress of an installation. | read | read |  | yes |  |
| `pause` | Suspend a running solver. | write | run |  | yes |  |
| `project` | One project: files, studies, recent runs, requirement status and open kernels. | read | read |  | yes |  |
| `project_create` | Create a new project (optionally from an example) in the projects folder. | write | edit |  | yes | yes |
| `project_forget` | Remove a project from the list. Its files are kept. | write | any | always, the owner's decision | yes |  |
| `project_open` | Open an existing folder as a project. Nothing in it runs. | write | any | always, the owner's decision | yes | yes |
| `project_trust` | Choose whether all agents may run code in this project without asking. agent_set does it for one. | write | any | always, the owner's decision | yes |  |
| `projects` | List the projects Crimson knows, and example projects that can be created. | read | read |  | yes | yes |
| `read_file` | Read a project file (text, or base64 for binary files), whole up to 8 MB. offset and limit read a part of a file of any size, version an earlier version from file_history. | read | read |  | yes |  |
| `report` | Write a report (Markdown and HTML with plots) of runs and requirements into reports/. | write | edit |  | yes |  |
| `requirements` | The project's requirements and whether the latest runs meet them. | read | read |  | yes |  |
| `rerun` | Reproduce a run from its saved input snapshot and parameters. | write | run | code, hardware |  |  |
| `resume` | Continue a paused solver. | write | run |  | yes |  |
| `retry` | Run a finished job again with the project's current files. | write | run | code, hardware |  |  |
| `run` | Run a study or an operation as a job, and wait for it up to wait seconds. capability has the schema of params. | write | run | code, hardware | yes | yes |
| `run_log` | Solver output of a run from an offset; offset -1 reads the tail. | read | read |  | yes | yes |
| `runs` | A project's run history, newest first. | read | read |  | yes | yes |
| `samples` | Read chosen curves of a run as a small table: joint angles, currents, sensors, body positions. Without channels: what there is, with extremes. While the run is going: its live telemetry. | read | read |  |  |  |
| `save_requirements` | Replace the project's requirements (pass/fail rules on study metrics). | write | edit |  | yes |  |
| `save_settings` | Change settings. Isolation and the number of parallel jobs apply after a restart. | write | any | always, the owner's decision | yes |  |
| `save_study` | Create or replace a study after checking it against its operation. What you replace stays in file_history. | write | edit |  | yes |  |
| `settings` | Settings of this Crimson: isolation, jobs at once, terminal on other devices. | read | read |  | yes |  |
| `skill` | Read one skill: the commands, expected numbers, limits and what to do about errors. | read | read |  |  |  |
| `skills` | Crimson's own instructions for agents, by area. Read the one that fits with the skill action before you start. | read | read |  |  |  |
| `studies` | List a project's studies (saved simulation configurations). | read | read |  |  | yes |
| `study` | Read one study. | read | read |  | yes |  |
| `telemetry` | Live samples of a run that reports them, from index after: time and named values. | read | read |  | yes |  |
| `tools` | Solver tools found on this computer, their versions, licenses and how to install missing ones. | read | read |  | yes | yes |
| `validate` | Check a study or operation without running it: resolved SI parameters, inputs, number of runs and missing tools. | read | read |  | yes |  |
| `view` | One result view (plot, table, mesh, field, animation or 3-D scene). samples reads single curves. | read | read |  | yes |  |
| `write_file` | Create or replace a project file. Run results cannot be written. What you replace stays in file_history. | write | edit |  | yes |  |
<!-- /actions -->

## HTTP paths that are not actions

| Path | For agents |
| --- | --- |
| `POST /api/v1/actions/{name}` | The actions above, with a token |
| `GET /api/v1/session` | The same with a token. Who you are and what you may do is in `agents`, the version in `tools` |
| `GET /api/v1/events` | With a token, only what the agent may see. Elsewhere `get_run` with `wait`, `run_log` and `telemetry` follow a run |
| `GET /api/v1/files/{project}/{path...}` | With a token, in its projects. Elsewhere `read_file`, in parts for large files |
| `GET /api/v1/runs/{project}/{run}/{path...}` | The same, or `artifact` |
| `/api/v1/terminal/` | Refused: a shell takes keystrokes, and nobody reviews them one by one. Use `run` with a script operation, or `kernel_run` |
| `/api/v1/lsp/` | Refused: language servers serve the editor as somebody types. Use `run` with an operation that compiles or checks, or `validate` |

## What the page does with several actions

| In the page | Actions |
| --- | --- |
| Add files from this device | `write_file` with `base64`, up to 8 MB in one call |
| Download a file, a result or a picture | `read_file`, `artifact` |
| Copy, rename or move a file | `read_file`, `write_file` with `create_only`, `delete_file` |
| Notebook | `kernel_run` for a cell, `write_file` to save, `kernel_interrupt`, `kernel_reset` |
| Compare, parameter sweeps, chains | `compare`; `run` with `sweep`, `optimize`, `convergence` or `then` |
| Project settings, open a folder, remove a project | `project_trust`, `project_open`, `project_forget` |
| Agents: level, projects, limits, tokens | `agents`, `agent_set`, `agent_token`, `agent_revoke` |
| Solver packs: unpack, verify, delete | `packs`, `pack_install`, `pack_verify`, `pack_remove` |
| Earlier versions of files | `file_history`, `read_file` with `version`, `file_restore` |

Theme, side bar width and open folders are kept in the browser and are nobody
else's business.

## Commands

| Command | For agents |
| --- | --- |
| `do`, `projects`, `new`, `open`, `studies`, `run`, `runs`, `jobs`, `logs`, `result`, `cancel`, `capabilities`, `doctor`, `actions` | Call the actions above with the caller's identity |
| `token` | `agent_token`, `agent_revoke`, `agents` |
| `skills` | `skills` and `skill`. `install` writes them as files on the computer that runs the command |
| `licenses` | `licenses` |
| `setup` | `pack_install`, `packs`, `pack_verify` |
| `version`, `help` | `tools` has the version |
| `mcp` | The way in for MCP clients, always as an agent |
| `app`, `serve`, `stop`, `sol`, `sol-install` | No action: they start and stop the program that answers the actions, or install it. Who runs them has a shell as the owner |
