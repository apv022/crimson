# HTTP API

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
`approval`, `activity`, `reset` (reload everything). Progress arrives in `run`
events.

The list of actions with their input schemas is the `actions` action.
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
| `POST api/v1/lsp/open` `{project,language}` | `{"id"}` |
| `GET api/v1/lsp/{id}/stream` | events `message` (one JSON-RPC message) |
| `POST api/v1/lsp/{id}/send` | body: one JSON-RPC message |
| `POST api/v1/lsp/{id}/close` | |
