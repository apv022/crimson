# How to reach Crimson

Everything Crimson does is an action with a typed JSON input. Agents use them
through Sol: `sol do crimson.ACTION --json --args JSON`. The same actions, with the
same checks and approvals, are the tools `crimson_ACTION` over MCP (`crimson mcp`),
`crimson do ACTION --json JSON` in a shell without Sol, and
`POST api/v1/actions/ACTION` over HTTP, which the web page uses.

## For agents

```sh
sol do --help                                                            # which apps there are
sol do crimson.skills --json                                             # instructions by area
sol do crimson.skill --json --args '{"name": "robotics-simulation"}'
sol do crimson.capabilities --json --args '{"query": "robot arm motor"}' # find an operation
sol do crimson.capability --json --args '{"operation": "robot.simulate"}' # its input schema and metrics
sol do crimson.file_format --json --args '{"format": "experiment"}'      # the schema of a file you write
sol do crimson.actions --json --args '{"name": "run"}'                   # the exact schema of an action
```

All schemas are plain JSON Schema. `params` of `run` is the `input` that
`capability` returns. Three calls lead from nothing to a call that runs.

- **Help in Sol.** `sol do --help crimson` lists the actions with what each returns.
  `sol do crimson.run --help` writes out the nested parts, with `*` for what is
  required. Sol's own schema has types, required fields, lists and choices, but no
  texts, units, limits or "number or text", so the exact schema is in `actions`.
- **Nested values** go in one `--args` object. Sol splits a flag such as
  `--checks` at commas. `--args -` reads standard input.
- **Experiment files.** `file_format` without `part` gives an outline that names the
  parts. `"part": "actuators.dc-motor,sensors.encoder,control.joint-trajectory"`
  gives those, and `"part": "all"` everything (31 KB). The table behind it is
  compared with the compiler field by field in `internal/model/format_test.go`, and a
  controller's fields come from the top of its own source.
- **Short answers.** Everything that comes through `sol do` is short, also for the
  owner in a shell, and so is every answer to an agent. `"full": true` gives the
  complete record.
- **Errors** have a code and a message that names the place, what is allowed
  there and which action has the schema:
  `bad_request: run: sweep.param: is required; the actions action with name "run" has the input schema`.
- **What you may do** is in `agents`: your level, projects and limits. Too low a
  level answers `forbidden` and names the one that is needed; a project outside
  your list is `not_found`.
- **Approval.** Code, hardware, deletion and stopping the owner's run answer
  `{"approval": "ap-...", "status": "pending"}`. Poll `approval` with that id, or
  take it back with `approval_withdraw`.
- **What the owner decides** can be asked for the same way, and always waits:
  `agent_set`, `agent_token`, `agent_revoke`, `project_open`, `project_forget`,
  `project_trust` and `save_settings`. `approve` and `deny` are refused.
- **What you replaced or deleted** is in `file_history`, and `file_restore` puts it
  back. `read_file` and `artifact` read files of any size with `offset` and `limit`.

[AGENT-ACCESS.md](AGENT-ACCESS.md) lists every action, its level and whether it asks.

There are no short commands for single actions, on purpose: one interface, and
it describes itself.

## HTTP

Everything the UI does goes through these endpoints. All paths are relative to
the page (the Sol proxy may serve Crimson under a prefix).

| Request | Meaning |
| --- | --- |
| `GET api/v1/session` | `{"actor":{kind,id},"version","mode":"local\|sol","terminal":bool}` |
| `POST api/v1/actions/{name}` | JSON arguments. `200 {"result":...}`, `202 {"result":{"approval","status":"pending"}}`, or `4xx/5xx {"error":{"code","message"}}` |
| `GET api/v1/events` | Server-sent events; resume with `Last-Event-ID`. Each `data:` is `{id,time,type,project,run,data}` |
| `GET api/v1/files/{project}/{path}` | Download a project file (`?download=1` forces saving) |
| `GET api/v1/runs/{project}/{run}/{path}` | Download a run's `run.json`, `output.log` or work file |

Error codes: `bad_request`, `not_found`, `forbidden`, `unavailable` (a tool is
missing), `conflict`, `unauthorized`.

Event types: `run` (data: run summary), `log` (data: `{offset,text}`),
`approval`, `activity`, `reset` (reload everything). An agent's stream leaves out
what it may not see, and ends when its token is revoked. Progress arrives in `run`
events.

An approval holds for exactly what was reviewed: the operation and parameters,
also when they come from a study or an earlier run (shown as the preview
`request`), and the contents of every input file, those of a sweep over files
included. If anything changed, approving answers with an error and nothing runs.
An approval given in Sol's inbox covers deletions only; code and the owner's
decisions are asked about here. Their preview `change` says in lines what would
be different, and approving answers with an error when that is no longer so.
Approving `agent_token` answers with `secret`, the new token, once and only to the
owner.

The list of actions with their input schemas is the `actions` action (agents
get the schemas with `name`, or with `full`).
Result types: see `internal/op/result.go` (views), `internal/jobs/record.go`
(runs) and `internal/actions`.

`capability` with `form: true` adds `form`: the full parameter schema with
titles, units, ranges and order. The UI builds its forms from it. `validate`
also checks sweep and optimise values, as `run` does.

## Terminal and language servers

Owner only, server-sent events one way and POST the other (no WebSockets,
which the Sol proxy refuses):

| Request | Meaning |
| --- | --- |
| `POST api/v1/terminal/open` `{project,cols,rows}` | `{"id"}` |
| `GET api/v1/terminal/{id}/stream` | events `data` (base64 bytes), `exit` (`{"code"}`) |
| `POST api/v1/terminal/{id}/input` `{data}` | base64 bytes |
| `POST api/v1/terminal/{id}/resize` `{cols,rows}` | |
| `POST api/v1/terminal/{id}/close` | |
| `POST api/v1/lsp/open` `{project,language,trust?}` | `{"id","root"}`; languages `c`, `cpp`, `go`, `python`, `rust` |
| `GET api/v1/lsp/{id}/stream` | events `message` (one JSON-RPC message), `exit` (`{"code","reason"?}`) |
| `POST api/v1/lsp/{id}/send` | body: one JSON-RPC message |
| `POST api/v1/lsp/{id}/close` | |

Both streams resume with `Last-Event-ID`. Successful POSTs answer `{}`; an
ended session answers `not_found`.

Terminal: at most 8 at once, the last 256 KiB of output are kept, input is at
most 256 KiB per request, and a terminal nobody watches or types into is
closed after 30 minutes. From another device, or through Sol, it is `forbidden`
until the owner sets `remoteTerminal`. Without bubblewrap it is `unavailable`,
unless isolation is switched off.

Language servers: `root` is the project's file URI, and every file the editor
names must be under it (`forbidden` otherwise). Crimson fills in the workspace
fields of `initialize`. The editor answers the server's own requests, such as
`workspace/configuration`. `rust` answers `forbidden` until sent with
`"trust": true`, because rust-analyzer runs the project's build scripts; ask
the owner first. An `exit` with a `reason` means messages were lost and the
server must be opened again. At most 6 run at once; one without a listener
stops after 10 minutes.
