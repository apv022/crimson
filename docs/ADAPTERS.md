# Adding a solver adapter

An adapter turns a tool into typed operations. One package per domain in
`internal/adapters/<domain>`, registered from `init`, and imported by its own
file `internal/adapters/all/<domain>.go`:

```go
package all

import _ "github.com/apv022/crimson/internal/adapters/<domain>"
```

## Operations

```go
tools.Define(tools.Def{ID: "ngspice", Name: "ngspice", Binaries: []string{"ngspice"},
    VersionArgs: []string{"-v"}, VersionRe: `ngspice-(\S+)`, License: "BSD-3-Clause",
    Homepage: "https://ngspice.sourceforge.io/", Domain: "electronics",
    Install: map[string]string{"apt": "ngspice", "pacman": "ngspice"}})

op.Register(op.Func{S: op.Spec{
    ID: "circuit.ac", Domain: "electronics", Title: "Frequency response",
    Summary: "Small-signal response of a linear circuit.",
    Needs:   []string{"ngspice"},           // or "python:numpy,scipy"
    Params:  schema.Obj(
        schema.R("netlist", schema.FilePath("Netlist", ".cir")),
        schema.F("start", schema.Qty("From", "Hz").With("10 Hz")),
    ),
    Metrics:     []op.MetricDoc{{Name: "f_3db", Unit: "Hz", Description: "..."}},
    Assumptions: []string{"Linearised about the DC operating point."},
}, F: runAC})
```

- `schema.Qty` accepts a number in the given unit or text such as `"4.7 kOhm"`;
  the operation receives the number in that unit. See `internal/units`.
- File parameters (`schema.FilePath`) are copied from the project into the
  run's working folder, hashed and recorded. Read them with `env.Input`.
- Run programs only with `env.Exec` (or `env.Script` for a Python helper
  embedded with `//go:embed`). They are sandboxed, have no network and can
  write only in the working folder. Print `@@progress 0.5 message` to report
  progress. Get tools with `env.Tool(id)` and `env.Python("numpy", "scipy")`
  so their versions are recorded.
- Return `op.Result`: metrics (stable snake_case names with units), views
  (plot, table, mesh, field, anim, image, text), warnings, assumptions,
  diagnostics with file and line where possible. Files left in the working
  folder become downloadable artifacts.
- Check for the tool's own failure signs. Several tools exit 0 on error.

## Risk

Programs can leave links in the run folder that lead out of it, and adapter
code is not in the sandbox. Once a program has run, touch files only with
`env.Read`, `env.ReadJSON`, `env.Write`, `env.Create`, `env.Mkdir` and
`env.Remove` (or the `...In` functions of `internal/safepath`), never with `os`.
Give `schema.FilePath` its extensions; a file of another kind is then refused.
Numbers and sizes read from files must be checked before they are multiplied or
used to allocate.

`Safe` operations must never execute code taken from a parameter or project
file. Input decks of many tools can run programs (ngspice `.control`, Gmsh
`SystemCall`, OpenFOAM `#codeStream`, script languages). Either generate the
deck yourself from typed parameters, or declare `Risk: op.Code` so agents
need the owner's approval. A keyword filter is not a security boundary.
Anything that touches a physical device is `op.Hardware`.

## Kernels and old formats

A persistent interpreter implements `kernel.Language` and calls
`kernel.Register`. A converter for an old file format calls
`study.RegisterMigrator`.

## Studies, checks and examples

An example is a folder in `examples/` that is a normal project:

```
crimson.json   {"format":"crimson-project/2","name":...,"description":...,
                "example":{"domain":"electronics","needs":["ngspice"]}}
studies/*.json {"format":"crimson-study/1","title","operation","params",
                "sweep"?,"optimize"?,"convergence"?,"checks":[{"metric","op",
                "value","tolerance","source"}],"assumptions"?}
requirements.json  optional, {"format":"crimson-requirements/1","requirements":[...]}
README.md      what it shows, the reference values and their derivation,
               known limits
models/, data/ inputs
```

Every check names where its reference value comes from (an analytical formula
or a citation). Never tune a tolerance to hide a wrong answer.

## Skills

`skills/<name>/SKILL.md`, following the Agent Skills format: front matter
`name` (same as the folder, lower-case and hyphens) and `description` (at most
1024 characters, saying when to use it). Cover: what it is for, commands
(`sol do crimson.ACTION --json --args JSON`; `cmd/crimson/skill_test.go` checks each one), inputs and outputs,
invariants, test cases with expected numbers, valid assumptions, limits and
how to recover from errors. Write only what you ran.

## Domain notes

`docs/domains/<domain>.md`: exact supported operations, what is not
supported, tool versions tested, licences, install commands for Ubuntu and
Arch, and links to the upstream documentation used.

## Tests

Run the real tool through the job manager (see
`internal/jobs/manager_test.go`), compare against reference values with
stated tolerances, and cover failure: bad input, solver error, cancel. Skip
only when the tool is not installed.
