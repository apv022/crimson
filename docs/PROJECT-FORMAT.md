# Project format

A project is a folder. There is no database: copying the folder copies the
project with its studies, requirements and run history. Opening a project reads
files and never runs anything in it.

```text
my-project/
  crimson.json        name and format; marks the folder as a project
  requirements.json   optional pass or fail rules
  studies/*.json      saved simulation set-ups
  models/  data/  notes/
  reports/            reports and exports that Crimson writes
  runs/<id>/          one folder per run
```

`crimson new` makes these folders. Only `crimson.json` is needed; other files
and folders can have any name. Crimson refuses to open symbolic links inside a
project.

Project settings that grant trust, such as letting agents run code, are not in
the folder. They are in Crimson's state folder, so an imported project cannot
give itself permissions. The project id is derived from the folder's path, so a
moved folder has to be opened again and starts without that trust.

## crimson.json

```json
{
  "format": "crimson-project/2",
  "name": "Cantilever beam",
  "description": "Optional text",
  "created": "2026-12-31T20:00:00Z"
}
```

`crimson-project/1` is read as well. Examples add an `example` object with their
domain and tools, which only the examples list uses. `units` is reserved for a
preferred display system; no code uses it yet.

## Studies

`studies/<name>.json` is one set-up of one operation. Unknown fields are errors.

```json
{
  "format": "crimson-study/1",
  "title": "Mesh convergence",
  "operation": "fem.static",
  "params": { "geometry": { "shape": "box", "length": "100 mm" } },
  "sweep": { "param": "mesh.size", "values": ["10 mm", "5 mm", "2.5 mm"] },
  "convergence": { "metric": "strain_energy", "size": "h" },
  "checks": [
    { "name": "Strain energy", "metric": "extrapolated", "op": "within",
      "value": "9.59667 mJ", "tolerance": "1 %", "source": "Timoshenko beam" }
  ],
  "assumptions": ["The clamp is rigid."]
}
```

(`params` is shortened here; see `examples/cantilever`.)

| Field | Meaning |
| --- | --- |
| `operation`, `params` | See `crimson capabilities OPERATION`. Quantities are numbers in the parameter's unit or text with a unit |
| `sweep` | `param` with `values`, or with `from`, `to`, `steps` and optional `log`. At most 500 runs |
| `optimize` | `param`, `from`, `to`, `metric`, `goal` (`min`, `max`, `target`), `target`, `runs` (4 to 100, default 20). Not together with `sweep` |
| `convergence` | For a sweep over a resolution: `metric`, and `size`, `h` if smaller is finer, `n` if larger is finer |
| `checks` | Rules on metrics, below |
| `assumptions`, `description`, `title` | Text |

A `param` path uses dots, and picks a list item by its `ref`, `name`, `id` or
index: `components[R1].value`, `mesh.size`.

### Checks

| Field | Meaning |
| --- | --- |
| `metric` | The metric's name |
| `op` | `<=`, `>=`, `<`, `>`, `==`, `within`, `between` |
| `value` | A number or a quantity with a unit; `[low, high]` for `between` |
| `tolerance` | `"2 %"` of the value or `"0.1 mm"`. `within` and `==` use 1 % when it is missing |
| `name`, `source` | Shown in the result; `source` says where the value comes from |

The outcome is `pass`, `fail` or `unknown` (the run has no such metric, or the
units do not match). A failed check does not change the run's status, but
`crimson run` then exits with code 4. In a sweep, checks on ordinary metrics
apply to every child run and checks on convergence metrics to the parent.

## Requirements

```json
{
  "format": "crimson-requirements/1",
  "requirements": [
    { "id": "BR-1", "name": "Light", "text": "The bracket weighs at most 250 g.",
      "study": "dimensions", "metric": "mass", "op": "<=", "value": "250 g" }
  ]
}
```

A requirement is a check with an `id`, a `text` and the `study` that gives the
evidence. It is evaluated on every run of that study. `crimson do requirements`
judges it against the newest successful run, not counting the parent run of a
sweep.

## Runs

```text
runs/20270101-001311-68a3cc/
  run.json     the record
  output.log   what the solvers printed, up to 20 MB
  views/       0.json, 1.json ...: one file per plot, table, mesh ...
  work/        copies of the inputs and everything the solver wrote
```

The id is the UTC time and six random hexadecimal digits. Run results cannot be
written through Crimson. `delete_run` removes a run folder. `work/.home` and
`work/.tmp` are the solver's private home and temporary folders; some
operations also leave helper files in `work/.crimson`.

`run.json`, format `crimson-run/3`:

| Field | Meaning |
| --- | --- |
| `id`, `title`, `operation`, `study`, `kind` | What ran; `kind` is `sweep` or `optimize` for a parent run |
| `status` | `queued`, `running`, `paused`, `succeeded`, `failed`, `cancelled`, `interrupted`, `timeout` |
| `actor` | Who asked: `kind` (`person`, `agent`, `app`), `id`, `via` |
| `created`, `started`, `finished`, `timeoutSeconds` | Times in UTC |
| `params`, `resolved` | Parameters as given, and with defaults filled in and units converted |
| `inputs` | `path`, `sha256` and `bytes` of each input file |
| `solvers` | `name`, `version` and `path` of each program used |
| `sandbox`, `usage`, `crimson` | Isolation, resource use, Crimson version |
| `metrics`, `checks`, `check` | Results, check outcomes, and the worst outcome |
| `views`, `artifacts` | Result views and produced files (at most 400 listed; hashed up to 128 MB each) |
| `warnings`, `assumptions`, `diagnostics`, `error` | Messages; `error` has a `code` and a `message` |
| `parent`, `children`, `point` | Links between a sweep and its runs, and the swept value |
| `retryOf`, `rerunOf` | The run that this one repeats |
| `owner` | The process that runs the job; only while it is active |

`usage` has the wall time, CPU time, peak memory and number of processes. With
bubblewrap, CPU time and peak memory cover only the outer process and are far
too low at present; the wall time is right.

`crimson do export --run ID --format zip` packs a run into `reports/` (up to
200 MB); `--format csv` writes its plots and tables.

## Version control

Git works on a project as on any folder. Crimson's `git_commit` leaves `runs/`
out unless it is named.

## Earlier projects

Two older formats exist: the Electron prototype's and the first Go rewrite's
(`crimson-project/1`). Both open as they are, and nothing is written when they
do. Their run history is listed and their plots can be viewed, but old runs
cannot be run again.

`crimson do migrate --project PATH` adds files and never changes existing ones.
Add `--dry-run` to see the list first.

| Old file | Becomes |
| --- | --- |
| no `crimson.json` | a manifest and the standard folders |
| `.cir` netlists that the importer supports, `*.crimson-circuit.json` and the prototype's circuit JSON | `circuit.tran` studies |
| `*.scene.json` mass-spring scenes, with their sweep | `physics.mass-spring` studies |
| solver requests in `scenes/` and `experiments/` | physics studies |
| `cad/*.json` boxes and cylinders | `cad.assembly` studies |

A file is skipped, with the reason, if it cannot be converted or if a study of
that name already exists.

The prototype's planning canvas (wireframe designs) was not carried over. Its
`wireframe/*.json` files stay in the project and open as text; there is no
editor or converter for them.
