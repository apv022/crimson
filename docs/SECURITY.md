# Security

This describes what the code does, including where it falls short. It has not
been reviewed by an outside party. Statements marked "checked" were tried with
the real program on Ubuntu 24.04.

## What is trusted

| | Trusted? |
| --- | --- |
| The owner: whoever holds the owner secret, runs the CLI as your user, or uses a paired device through Sol | Yes, for everything |
| Agents and other Sol apps | As far as the owner set for each of them. Without a setting: to read and edit projects and run safe operations. Never to run code unasked, use hardware, delete or decide for the owner |
| Project files, imported models, solver output | No. They are data |
| Solver programs | Their code is trusted as installed; their input is not, so they run in a sandbox |
| Other people on Sol | No. They are refused |

## Who is calling

**Local server.** `crimson serve` listens on 127.0.0.1 and refuses other
addresses without `--allow-remote`. It answers only to known host names, which
stops a web page from reaching it through a rebound DNS name, and refuses API
requests that a browser marks as coming from another site (both checked).

- The owner's secret is random and kept in `owner.key` in the state folder. The
  sign-in link carries it. Opening the link hands the page a session token,
  derived from the secret, which it keeps in the browser storage of that one
  address and port and sends itself. No cookie is set, because a browser would
  send a cookie to every port on 127.0.0.1. The link is not single use: it and
  the session work until `owner.key` is deleted and the server restarted.
- Pictures, downloads and live updates cannot send a header, so their addresses
  carry the session token. The server accepts it there for reading only. Still,
  **a copied download or picture address signs its holder in to read all your
  projects**, if they can reach the server. Do not share one.
- Each agent has its own token, from the Agents page or `crimson token add NAME`.
  Only its hash is stored. Revoking works at once, also in a running server and
  for an event stream that is open (checked).
- There is no encryption. Beyond this computer, use Sol, a VPN or SSH.

**Sol.** The daemon signs callers in and passes their identity in headers that
it strips from anyone else's requests. Crimson relies on that. Only the owner's
own devices and agents are accepted.

**State folder.** `~/.local/state/crimson` (or `CRIMSON_HOME`) holds the owner
secret, token hashes, approvals, settings and the activity log, readable by your
user only (folder mode 0700 when Crimson creates it, files 0600).

## What agents can and cannot do

### What the owner sets

On the Agents page, or with the action `agent_set`, the owner sets for each agent
and each other Sol app:

- a **level**, each including the one before it: `read`; `edit` (files, studies,
  reports, Git); `run` (safe operations, and asking for code); `code` (code
  without asking, in the listed projects, so it needs a list);
- its **projects**: all, or a list. The others do not exist for it. It gets "no
  project" for their names, ids and paths, and sees none of their runs,
  activity, events, downloads or requests;
- **limits**: jobs queued or running at once (a sweep counts as one), and the
  time of one run.

Settings belong to the identity that the token or Sol verified, and an app is
somebody else than an agent with the same name. They are applied in the one
function that all calls pass, and in the downloads and the event stream, which
are not actions. An agent without settings has the level `run`, all projects and
no limits of its own. `project_forget` takes the project from every agent's list.

A project inside another project's folder is part of that folder: who may use
the outer one reads and writes the inner one.

### With the default settings

All agents together can have 200 runs queued or running at once, and 20 requests
each can wait for the owner.

Without asking, an agent can:

- list every project Crimson knows and read all of their files, runs and logs;
- see the activity log and the approval queue, including previews of what other
  agents asked for, but not what they asked the owner to decide (below);
- create projects in the projects folder, and create or replace files, studies,
  requirements and reports in any known project;
- run safe operations, also in sweeps of up to 500 runs;
- cancel runs of agents, pause and resume any run, and interrupt or reset a
  notebook kernel;
- start a Git repository and commit. Commits carry the owner's Git name and
  email, and only the activity log says that an agent made them.

Only after the owner approves, an agent can:

- run an operation with risk `code`, or code in a notebook kernel. The owner can
  allow this in advance, for all agents in one project (`project_trust`) or for
  one agent in the projects of its list (the level `code`);
- run an operation with risk `hardware`. This always asks;
- delete a file or a run. This always asks;
- stop a run that the owner started. This always asks;
- do what is the owner's to decide: open a folder, forget or trust a project,
  change settings, change what an agent may do, make or revoke a token. This
  always asks, in Crimson's own queue, at every level. The request shows each
  value before and after, and holds only while that is still true.

Never, through Crimson:

- approve or deny requests, its own included. It can take its own back
  (`approval_withdraw`);
- receive a new token. The one who approves it sees it once; the request, the
  logs and the agent that asked get only a note (checked);
- learn what there is outside its projects by asking for it: the answer to
  `project_open` or `agent_set` is the same whether the folder or project exists;
- open a terminal or a language server;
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
without asking. What it replaces or deletes with Crimson's actions is kept, and
`file_history` and `file_restore`, or "Earlier versions" in the page, bring it
back. The copies are in the state folder, where code in a project cannot reach
them: for each project 2000 versions or 256 MB, an agent's own first to go. A file
over 32 MB is not kept, so an agent cannot replace it. What code in a kernel or a
terminal overwrites is not kept at all. Keep projects in Git.

An agent can also write a script or a study that you run later, and what you start
yourself asks nobody. The study page says when an agent was the last to write the
code it is about to run, or the study itself. Read it first.

`sol do` in your own shell looks like you to Crimson, and the one typing may be an
agent. So what only the owner decides waits in Crimson's queue there too. The rest
is done as the owner's.

## The sandbox

Solvers, scripts, kernels, Git, the terminal and language servers run isolated.
There are two ways, and Crimson uses the first that works on the computer:

1. **[bubblewrap](https://github.com/containers/bubblewrap)**, which gives a
   program its own view of files, processes and network. Crimson tries the one
   it brings along, then the installed one.
2. **Landlock with a system call filter.** This needs no other program, no user
   namespaces and no privileges: Crimson's own binary starts the solver, gives
   up its rights first, and stays beside it as a monitor. It needs Linux 5.13
   or newer on x86-64, with Landlock switched on, as Ubuntu, Debian, Fedora and
   Arch do.

Both are tried out when Crimson starts, not assumed. A filter on words in input
files is not used as a boundary anywhere.

A job's process, under both:

- reads `/usr`, the system library folders, `/etc`, `/opt`, and the install
  folder of the tool if it is somewhere else. Private files under `/etc`, such
  as `/etc/shadow` and private keys, are kept from it even when Crimson runs as
  root, and a tool in a private home folder brings in only its own files;
- writes only to the run's working folder and temporary files of its own;
- cannot read or change anything in `/home`, `/root`, `/run`, the rest of the
  project, or Crimson's state folder;
- has no network, not even to 127.0.0.1;
- cannot signal, inspect or change a process that is not its own;
- cannot use system calls that solvers do not need and attacks on the kernel
  do: mount, new namespaces, `ptrace`, `bpf`, `io_uring`, `userfaultfd`, the
  kernel's key store, loading kernels or modules, and others. Only C programs
  built with sanitizers may `ptrace`, among their own processes;
- gets a small fixed environment, a private HOME, no capabilities and no way to
  gain privileges, even when Crimson runs as root;
- is limited as described below.

`crimson doctor --isolation` (the `check_isolation` action) tries all of this
from the inside, for both ways, and prints what happened. Run it once on your
computer.

### What differs under Landlock

| | bubblewrap | Landlock |
| --- | --- | --- |
| Files outside | Do not exist | Exist but cannot be opened or listed. A program that knows a path can see that it exists, its size and its times |
| Other processes | Invisible | Cannot be touched, but their names and command lines can be read, as by any user of the computer |
| Network | A network of its own with only 127.0.0.1 in it | No network sockets at all, so programs that talk to themselves over 127.0.0.1 fail. The names of network interfaces can be read |
| `/tmp` | Private, in memory | Not writable. `TMPDIR` points into the run folder, and the C library's `tmpfile` is redirected there; a program that insists on `/tmp/name` fails with "Permission denied" |
| Python's worker processes | Work | Work, through a private stand-in for `/dev/shm` |
| File owners and extended attributes | As usual | Cannot be changed |
| A program that leaves things running | Ends with its namespace | The monitor ends them |

Landlock itself does not cover file modes and times, parts of a folder that
must stay read-only, unix sockets, or, before Linux 6.12, signals. The filter
sends those calls to the monitor, which checks them and makes the allowed
changes itself. That is more code of Crimson's own at the boundary than with
bubblewrap, which is why bubblewrap is preferred.

Some parts get more:

| | Extra access |
| --- | --- |
| Notebook kernels | Can write the project, except `.git` and `runs/` |
| Terminal (owner only) | Can write the project; `.git/config` and `.git/hooks` are read-only |
| Language servers (owner only) | Read the project |
| Git actions | Read or write the project. Nothing a repository's configuration names is run; repositories that define filters, and `.git` files (worktrees, submodules), are refused |
| `avr.flash` | One serial device |

Solver packs are programs, so only those whose manifest hash is built into this
Crimson are unpacked: neither an agent nor a file in a project can bring its
own. Every file is checked, nothing is written outside the packs folder, and
deleting a pack needs approval when an agent asks. See [PACKS.md](PACKS.md).

`serial.monitor` opens the serial port in Crimson itself, without a separate
process.

### Limits

Every job is limited in wall time, CPU time and file size (4 GB each), in
memory (three quarters of the computer's, or of the container's around Crimson)
and to 512 processes at once. Memory and processes are counted over everything
the job started, five times a second; a job over the limit is stopped, and the
run says which limit and by how much. A program can pass the memory limit for a
moment before it is noticed, and if the computer runs out meanwhile, the kernel
ends the solver first. As a second line, ordinary users get a limit on new
processes from the kernel too. Python adapters, FreeCAD and Gmsh also have
limits on address space, which fail a single huge request at once.

Cancel, pause and resume reach every process of a job, also those that changed
their session, process group or parent. Nothing of a job outlives it, or
Crimson.

The terminal, kernels and language servers belong to long sessions: the
terminal and language servers have a limit on file size only, kernels the same
limits as jobs.

### When neither works

The `sandbox` setting decides:

| Setting | Behaviour |
| --- | --- |
| `auto` (default) | bubblewrap, else Landlock. If neither works, agents cannot run anything; **the owner can, with process limits only, and each log starts with a warning: such a program can read your files and use the network.** The terminal and language servers refuse to start |
| `required` | Runs only under bubblewrap or Landlock, for everyone |
| `off` | Process limits only, everywhere, also for agents |

`crimson doctor` prints the isolation in use on its second line, and why it is
not bubblewrap if it is not. Each `run.json` records the same. To insist on
isolation:

```sh
crimson do save_settings --sandbox required    # then restart the server
```

Ubuntu 23.10 and newer allow user namespaces only to programs that have an
AppArmor profile, so a bubblewrap in your home folder does not work there and
Crimson uses Landlock. To use bubblewrap all the same, an administrator can
give that one file a profile, with the path that `crimson doctor` shows:

```
# /etc/apparmor.d/crimson-bwrap, then: sudo apparmor_parser -r /etc/apparmor.d/crimson-bwrap
abi <abi/4.0>,
include <tunables/global>
profile crimson-bwrap /path/to/bwrap flags=(unconfined) {
  userns,
}
```

This was not tried: the test machine has no AppArmor. What was checked there:
both ways, from the inside; Landlock as an ordinary user without user
namespaces; and Landlock reduced to what the older versions in Linux 5.13 and
6.8 offer.

### What the sandbox does not do

- A bug in the Linux kernel could still let a program out. The filter makes the
  part of the kernel that a program can reach smaller.
- Code can use all CPU cores. Two jobs together can use more memory than one may.
- World-readable files in `/etc`, `/usr` and `/opt` are visible.
- Nothing limits how much a job writes in total, only each file.
- Looking for a tool runs its version command outside the sandbox, with your
  environment.

## Approvals

The owner sees who asks, the action and its arguments, its risk, and a preview
of the code and of up to eight files of 8 KB each. A run that names a study, or
repeats an earlier run, also shows what that study or run holds. The approval is
bound to all of it: the operation, the parameters and the SHA-256 of every input
file. If anything changes before the approval, nothing runs. A deletion is bound to the
file's SHA-256, and the owner's decisions to what they would change. Projects are
named by id and folders by their real path, so neither can come to mean another
one while the request waits. Requests expire after 24 hours; at most 50 can wait,
20 of them from one agent.

Under Sol, deletions by agents are asked for in Sol's Inbox, and once approved
there they run. That shows the arguments, not the file's content. Code, hardware,
stopping the owner's runs and the owner's decisions are asked for in Crimson,
because Sol cannot show or pin what they would do.

## Known gaps

- **Code approved for a kernel can read project files that changed since.** Only
  the cell's own text is fixed by the approval.
- **Where neither bubblewrap nor Landlock works, what the owner runs is not
  isolated** (see above).
- **A project with no Git repository** does not stop kernel or terminal code
  creating one with hooks, which your own `git` would later run there.
- **Run records are not signed.** A project from someone else can contain forged
  results that show as passed.
- **Agents can read every file of the projects they may use without asking,**
  including `.env` and `.git/config`. Keep secrets out of project folders. A
  folder that holds Crimson's own state cannot be opened as a project.
- **An earlier Crimson does not know agents' levels and projects.** Started on the
  same state folder, it gives every agent the default and drops the settings when
  it saves.
- **Sol mode trusts the identity headers on its socket.** That holds for Sol's
  Unix socket. Do not expose it on a TCP port.
- Nothing limits total disk use, or the memory and processes of the terminal and
  language servers.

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
