# Security

This describes what the code does, including where it falls short. It has not
been reviewed by an outside party. Statements marked "checked" were tried with
the real program on Ubuntu 24.04.

## What is trusted

| | Trusted? |
| --- | --- |
| The owner: whoever holds the owner secret, runs the CLI as your user, or uses a paired device through Sol | Yes, for everything |
| Agents and other Sol apps | To read and edit projects and run safe operations. Not to run code, use hardware or delete without the owner |
| Project files, imported models, solver output | No. They are data |
| Solver programs | Their code is trusted as installed; their input is not, so they run in a sandbox |
| Other people on Sol | No. They are refused |

## Who is calling

**Local server.** `crimson serve` listens on 127.0.0.1 and refuses other
addresses without `--allow-remote`. It answers only to known host names, which
stops a web page from reaching it through a rebound DNS name, and refuses API
requests that a browser marks as coming from another site (both checked).

- The owner's secret is random and kept in `owner.key` in the state folder. The
  sign-in link carries it. Opening the link sets a cookie (HttpOnly,
  SameSite=Strict, 30 days) and removes the secret from the address. The link is
  not single use: it works until `owner.key` is deleted and the server restarted.
- Each agent has its own token from `crimson token add NAME`. Only its hash is
  stored. Revoking works at once, also in a running server (checked).
- There is no encryption. Beyond this computer, use Sol, a VPN or SSH.

**Sol.** The daemon signs callers in and passes their identity in headers that
it strips from anyone else's requests. Crimson relies on that. Only the owner's
own devices and agents are accepted.

**State folder.** `~/.local/state/crimson` (or `CRIMSON_HOME`) holds the owner
secret, token hashes, approvals, settings and the activity log, readable by your
user only (folder mode 0700 when Crimson creates it, files 0600).

## What agents can and cannot do

Without asking, an agent can:

- list every project Crimson knows and read all of their files, runs and logs.
  Tokens are not limited to one project;
- see the activity log and the whole approval queue, including previews of what
  other agents asked for;
- create projects in the projects folder, and create or replace files, studies,
  requirements and reports in any known project;
- run safe operations, also in sweeps of up to 500 runs;
- cancel, pause and resume any run, and interrupt or reset a notebook kernel;
- start a Git repository and commit. Commits carry the owner's Git name and
  email, and only the activity log says that an agent made them.

Only after the owner approves, an agent can:

- run an operation with risk `code`, or code in a notebook kernel. The owner can
  allow this for one project in advance (`project_trust`);
- run an operation with risk `hardware`. This always asks;
- delete a file or a run. This always asks.

Never, through Crimson:

- approve or deny requests, change settings or trust, open an existing folder,
  or remove a project from the list;
- open a terminal or a language server;
- manage tokens from the command line while it is identified as an agent;
- write to `runs/`, or to `.git`, `.hg` and `.svn` folders, with `write_file`;
- name a file outside the project: absolute paths, `..` and symbolic links are
  refused.

### Limits of this

**An agent that has an unrestricted shell as your user is not confined.** It can
read `owner.key` and `server.json`, or run `crimson` without naming itself, and
is then the owner. `CRIMSON_AGENT=name` is a label that a cooperating agent
sets, not a barrier. To confine an agent, give it only a token or a Sol agent
key and no shell as the same user, for example in a container or under another
account.

Safe does not mean harmless to your work: an agent can overwrite project files
without asking. Keep projects in Git.

An agent can also write a script or Makefile that you run later. Read what it
changed (`crimson do git_diff`) before you run code it touched.

## The sandbox

Solvers, scripts, kernels, Git, the terminal and language servers run under
[bubblewrap](https://github.com/containers/bubblewrap) where it works. A
filter on words in input files is not used as a boundary anywhere.

A job's process (checked from inside a script):

- reads `/usr`, the system library folders, `/etc`, `/opt`, and the install
  folder of the tool if it is somewhere else;
- writes only to the run's working folder and a private `/tmp`;
- does not see `/home`, `/root`, `/run`, the rest of the project, or Crimson's
  state folder;
- has no network, not even to 127.0.0.1;
- gets a small fixed environment, a private HOME, and its own process, IPC and
  host-name namespaces; no new privileges;
- is limited in wall time, CPU time and file size (4 GB each). FreeCAD and
  OpenSCAD are limited to 12 GB of address space and Gmsh to 16 GB. Other tools
  have no memory limit.

Some parts get more:

| | Extra access |
| --- | --- |
| Notebook kernels | Can write the whole project, `.git` and `runs/` included |
| Terminal (owner only) | Can write the project; `.git/config` and `.git/hooks` are read-only |
| Language servers (owner only) | Read the project |
| Git actions | Read or write the project; hooks, external diff programs and file monitors are switched off |
| `avr.flash` | One serial device |

`serial.monitor` opens the serial port in Crimson itself, without a separate
process.

### When bubblewrap is missing

The `sandbox` setting decides:

| Setting | Behaviour |
| --- | --- |
| `auto` (default) | Uses bubblewrap if it works. **Otherwise jobs run with process limits only: they can read your files and use the network.** The terminal and language servers refuse to start |
| `required` | Refuses to run a job without bubblewrap |
| `off` | Process limits only, everywhere |

`crimson doctor` prints the isolation in use on its second line, and each
`run.json` records it. To insist on it:

```sh
crimson do save_settings --sandbox required    # then restart the server
```

Ubuntu 23.10 and newer can restrict unprivileged user namespaces through
AppArmor, which can stop bubblewrap for ordinary users. The test machine did not
have that restriction, so check the line on yours.

### What the sandbox does not do

- There is no seccomp filter and no limit on the number of processes. A bug in
  the Linux kernel could let a program out.
- Code can use all CPU cores and, without a memory limit, all memory.
- World-readable files in `/etc` and `/opt` are visible.
- If Crimson runs as root, sandboxed programs keep root's capabilities and can
  read `/etc/shadow` (checked). Run it as an ordinary user, where neither holds
  (checked).
- Looking for a tool runs its version command outside the sandbox, with your
  environment.

## Approvals

The owner sees who asks, the action and its arguments, its risk, and a preview
of up to eight files of 8 KB each. Approval binds the run to the SHA-256 of all
input files. If one changes before the approval, nothing runs (checked).
Requests expire after 24 hours, and at most 50 can wait.

Under Sol, deletions by agents are asked for in Sol's Inbox. Once approved there
they run without a second question.

## Known gaps

These were reproduced on the version this page was written for.

1. **The contents of a study are not part of an approval.** An agent can ask to
   run a study, then change the study file while the request waits. Approving
   runs the changed study: other code typed into the study, or even another
   operation, including a hardware one. The approval shows only the study's
   name. Until this is fixed, look at the study right before approving, or deny
   requests that name a study and ask for the operation and its parameters
   instead.
2. **Code approved for a kernel can read project files that changed since.** Only
   the cell's own text is fixed by the approval.
3. **A tool in `~/bin` or `~/.local/bin` exposes private files.** The sandbox makes the folder
   above a tool's `bin` readable. A program at `~/bin/python3` makes the whole
   home folder readable to jobs that use it, and one in `~/.local/bin` makes
   `~/.local` readable, including Crimson's own `owner.key`. Install solvers in a
   folder of their own, such as `~/.local/share/crimson/modules/NAME`.
4. **The session cookie is the owner secret.** Browsers send cookies to every
   port of a host, so another web server on 127.0.0.1 that you open in the same
   browser could receive it.

## Files and the web interface

Paths are resolved one component at a time and symbolic links are refused. The
page runs under a policy without inline scripts, styles or outside sources.
Project files are served as data under a policy that blocks scripts; PDF files
are the exception, for the browser's own viewer. CSV exports escape cells that
spreadsheet programs would read as formulas.

Crimson sends nothing to anyone: it has no telemetry and no update check, and it
never downloads a solver.

## Reporting a problem

Open an issue at <https://github.com/apv022/crimson/issues>. Do not put secrets
or private project files in it.
