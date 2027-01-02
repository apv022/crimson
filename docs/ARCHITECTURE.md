# Architecture

Crimson is one Go program. It holds the command model, runs the solvers as
separate processes, and serves one web interface. The desktop window, a browser,
the Sol app, the command line and agents all use that same core.

```text
 desktop window   browser   Sol daemon   crimson CLI   MCP client
       \             |           |            |            |
        \            |           |            |       crimson mcp
         +---- HTTP API and events ----+------+------------+
                          |
                 actions (one command model)
        permissions, approvals, activity log, typed inputs
                          |
      +---------+---------+----------+-----------+
      |         |         |          |           |
   projects   studies   jobs      kernels       git
   (folders)  checks      |          |
                     operations      |
                          |          |
                  sandbox (bubblewrap or Landlock)
                          |
        ngspice, Gmsh, CalculiX, OpenFOAM, FreeCAD, Python ...
```

If no server is running, the CLI and the MCP bridge start the core inside their
own process and use the same files. If one is running, they send their commands
to it, so its jobs continue after the command ends.

## Packages

| Path | Job |
| --- | --- |
| `cmd/crimson` | Command line, server start-up, in-process or remote connection |
| `internal/actions` | The command model |
| `internal/op` | What a solver adapter is: specification, environment, result, views |
| `internal/adapters/<domain>` | The operations; each registers itself |
| `internal/jobs` | Runs, sweeps, optimisation, recovery |
| `internal/sandbox` | Process isolation and limits |
| `internal/tools` | Finds solvers and their versions: the packs first, then the system |
| `internal/packs` | Unpacks, checks and removes the solver packs ([PACKS.md](PACKS.md)) |
| `internal/kernel` | Notebook sessions |
| `internal/workspace` | Registered projects, tokens, approvals, settings, activity |
| `internal/project`, `study`, `checks`, `units`, `schema` | The project format and typed values |
| `internal/server`, `events` | HTTP API and live events ([API.md](API.md)) |
| `internal/solapp`, `mcp` | The Sol manifest and endpoint, the MCP bridge |
| `internal/terminal`, `lsp` | Shell and language servers for the owner |
| `internal/desktop` | The native window |
| `web` | The interface: plain JavaScript modules, no build step |

## The command model

An **action** is a typed command such as `run`, `write_file` or `git_diff`. It
has an input schema, an effect (`read`, `write` or `destructive`) and sometimes
a risk. `crimson actions` lists them and `crimson actions NAME` prints an input
schema. `crimson do NAME --field value` calls one and prints JSON.

Every caller goes through one function, which:

1. finds the action and refuses `approve` and `deny` to everyone but the owner;
2. checks and fills in the arguments against the schema;
3. for other callers, applies what the owner set for them (`admit` in
   `access.go`): the level that the action needs, and the project, which from here
   on is an id;
4. files an approval request if the call is risky, destructive or the owner's to
   decide, and returns its id instead of a result;
5. runs the action, writes a line to the activity log and publishes an event.

The caller is an **actor**: `person` (the owner), `agent`, or `app` (another
Sol app). Agents get short results by default and ask for the whole record with
`full`.

An action declares what it needs: `Level` for agents, `Owner` when only the owner
decides, `Risk` or `Asks` when it depends on the call, and `Change`, the lines that
the owner reads and that the approval is bound to. A parameter that names a
project is called `project`, at the top level; a test checks that. What an agent
overwrites goes through `keep` first (`internal/workspace/history.go`).

## Operations

An **operation** is one solver workflow, such as `fem.static`. Its specification
declares parameters with units and ranges, the tools it needs, its risk, its
metrics and its assumptions. Forms in the interface, CLI help, agent
descriptions and the tables in [CAPABILITIES.md](CAPABILITIES.md) all come from
that specification. [ADAPTERS.md](ADAPTERS.md) explains how to add one.

A result has:

- **metrics**: named numbers with units, used by checks, sweeps and comparisons;
- **views**: plots, tables, meshes, grid fields, animations, images and text;
- warnings, assumptions, and diagnostics with file and line where known.

Files left in the working folder become downloadable artifacts.

## Jobs and provenance

`run` makes a folder `runs/<id>/` in the project, copies the input files into
its `work/` folder with their SHA-256, and queues the job. At most half the CPU
count run at once, and at least two; the `concurrency` setting changes that.
Each job has a time limit, 30 minutes unless the operation or the caller says
otherwise.

`run.json` records the actor, the parameters as requested and as resolved, the
input hashes, each program's path and version, the isolation used, resource use,
metrics, checks, artifacts with hashes, and the error if there was one.
[PROJECT-FORMAT.md](PROJECT-FORMAT.md#runs) lists the fields.

- `retry` runs the same request with the project's current files.
- `rerun` uses the saved copies of the inputs and refuses if they no longer
  match their recorded hashes.
- A sweep or an optimisation is a parent run whose points are ordinary child
  runs, each with its own inputs, log and record.
- Cancel sends SIGTERM to every process of the run and SIGKILL two seconds
  later. Pause and resume use SIGSTOP and SIGCONT.
- Stopping the server marks its active runs `interrupted`. After a crash, runs
  whose owner process no longer exists are marked `interrupted` when a server
  starts or the project is opened. Nothing is resumed by itself.

Solvers die with Crimson, even if Crimson is killed: the monitor beside each
one gets a signal then, and ends everything the solver started.

## Sandbox

Solvers run under bubblewrap, or under Landlock and a system call filter where
bubblewrap does not work. They see system programs read-only and can write only
in the run's working folder. They have no network.
[SECURITY.md](SECURITY.md) describes this exactly, including what happens when
neither works.

No helper program is needed for this. `internal/sandbox` starts Crimson's own
binary twice before each program (see `launch_linux.go`). The first is the
monitor: it adopts processes that lose their parent, ends what is left when the
program ends, reports the exit, CPU time and peak memory, and under Landlock
answers the system calls that need a look at their arguments
(`supervise_linux_amd64.go`). The second sets the limits, gives up its rights
and turns into the solver or into bubblewrap. Both start in an `init` function,
so test binaries have them too. The monitor uses about 7 MB, and starting a
program this way takes some 20 to 40 ms.

To test the second way on a computer where bubblewrap works, set
`CRIMSON_TEST_ISOLATION=landlock`, and `CRIMSON_TEST_LANDLOCK_ABI=4` to have
only what Linux 6.8 offers. Neither can switch isolation off.

## Approvals

A request from an agent that runs code, touches hardware, deletes something or is
the owner's to decide waits in a queue in Crimson's state folder for up to 24 hours. Invalid requests
are refused before the owner is asked. The request stores the input files'
hashes and a preview. Approving runs the call as the agent; if an input file
changed in between, the run is refused. The request also holds the study or
earlier run that the call names, and that is bound too. Under Sol only deletions
are approved in Sol's Inbox; everything else is approved in Crimson. The
known gaps are listed in [SECURITY.md](SECURITY.md#known-gaps).

## Events

One in-process stream carries run status, log text, approvals and activity. The
server sends it as server-sent events. A client that reconnects with the last id
it saw gets what it missed from a buffer of 2048 events, or a `reset` that tells
it to reload.

## Sol

`crimson sol-install DIR` writes a Sol app: the binary, an icon, and an
`app.json` generated from the action list. Only `approve` and `deny` are left out. The
Sol daemon starts the binary, signs callers in and passes on who they are:

- the owner's own devices act as the owner;
- Sol agents act as agents, and other Sol apps are treated like agents;
- other people's devices are refused.

Agents that delete something are asked for in Sol's Inbox. Runs of code wait in
Crimson's own queue, because whether a run is risky depends on its operation. So
do the owner's decisions, which have the approval `never` in the manifest: Crimson
asks for them itself, whoever calls, and shows what would change.

## MCP

`crimson mcp` offers every action but `approve` and `deny` as a tool named
`crimson_<action>`, over standard input and output. It always acts as an agent.
It accepts the handshake protocol versions 2025-03-26, 2025-06-18 and
2025-11-25, and the stateless requests of 2026-07-28. Results over 200 KiB are
cut with a note.

## The desktop window

`crimson app` starts a background server if none is running, then opens one
window that loads it from 127.0.0.1. Closing the window leaves the server and
its jobs running; `crimson stop` ends them. The window only loads Crimson's own
address. A clicked link to another site opens in the system browser.

The window is compiled only with the build tag `desktop`. Without it the same
program is a static binary with no graphics libraries, and `crimson app` prints
the address instead.

The window uses OpenGL only when `/dev/dri/renderD*` exists.
`CRIMSON_GPU=0` or `1` overrides that.

### Why Go with our own small WebKitGTK window

Five shells were measured on 31 December 2026: the Electron prototype, Electron
with a small test page, Wails v2, a direct WebKitGTK window written in C and
called from Go, and Tauri v2. Values are medians of 7 cold and 9 warm runs per
app, with the range in brackets.

| | Prototype (Electron) | Electron, test page | Wails v2 | Direct WebKitGTK | Tauri v2 |
| --- | ---: | ---: | ---: | ---: | ---: |
| App payload | 278.3 MB | 274.7 MB | 9.1 MB | 6.0 MB | 3.6 MB |
| System libraries linked, not in payload | 45 MB | 45 MB | 217 MB | 217 MB | 217 MB |
| Start, cold cache (ms) | 791 (699 to 908) | 567 (499 to 644) | 476 (419 to 501) | 431 (419 to 483) | 955 (916 to 1021) |
| Start, warm (ms) | 521 (471 to 661) | 304 (280 to 332) | 233 (214 to 326) | 238 (207 to 262) | 726 (711 to 735) |
| Idle memory, PSS (MB) | 292 (290 to 293) | 266 (264 to 267) | 217 (215 to 217) | 213 (212 to 214) | 203 (202 to 203) |
| Idle private memory (MB) | 155 (153 to 160) | 137 (136 to 138) | 137 (135 to 137) | 139 (138 to 139) | 129 (128 to 129) |
| Processes | 6 | 6 | 3 | 3 | 3 |
| Redraw CPU (% of a core) | 54 (47 to 62) | 52 (48 to 59) | 46 (39 to 51) | 45 (41 to 54) | 44 (41 to 46) |
| Starts without WebKitGTK installed | yes | yes | no | no; headless build yes | no |

The direct window was chosen because:

- it starts as fast as Wails and uses about the same memory;
- the same code builds as a static server without graphics libraries;
- it adds no third-party module, where Wails brings 15 and Tauri 374 packages
  and a second language.

The cost is that Crimson maintains the C code of the window itself.

Limits of these measurements:

- The prototype ran its full interface; the other four ran a much lighter test
  page. Compare shells with the second column. None of the figures predict the
  size or memory of Crimson today; the current binaries are about 14 MB.
- The memory saved over Electron is about 20 % by PSS and none by private
  memory.
- There was no GPU and no window manager, the display was virtual (Xvfb, X11),
  and everything ran as root on a 4-core virtual machine. Wayland was not
  tested.
- With OpenGL emulated on the CPU, all three WebKit shells used more memory than
  Electron (346 to 354 MB PSS) and about 250 % of a core while redrawing. That
  is why the window looks for a graphics device first.
- Start was measured to a message that the page sends after two animation
  frames, not to a photographed frame.
- Payloads are unpacked sizes, not installers.

Versions: Ubuntu 24.04, WebKitGTK 2.52.6, Go 1.27.5, Wails 2.17.8, Tauri 2.13.1,
Electron 33.4.11.
