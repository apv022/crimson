---
name: programming
description: Build and test source code in a Crimson project with Go, C or C++ (GCC, Make, CMake), Python (pytest, unittest) or Rust (Cargo), read compiler errors and test failures as file and line, and check that a build is reproducible. Use when asked to compile, test or verify code in a Crimson project, or to turn a program's output into checked metrics.
---

# Programming in Crimson

Operations: `go.build`, `go.test`, `cc.build`, `make.build`, `cmake.build`,
`python.test`, `cargo.build`, `cargo.test`, `code.reproducible`.
`sol do crimson.capability --operation go.test --json` gives the input schema and the metrics.

## Run

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.run --json --args '{"project": "P", "operation": "go.test", "wait": 50, "params": {"dir": "tool"}}'
```

- `dir` is a folder in the project, not the project's root. It is copied, so
  a build never changes the project.
- All of these run project code. As an agent, expect
  `{"status":"pending","approval":"ap-..."}`: tell the owner and poll the
  `approval` action. Do not try another route.
- `forbidden` with a level means that the owner gave you less than this needs.
  `agents` shows your level, projects and limits. Ask the owner, or file the wish
  with `agent_set`, which always waits for their yes.
- A file you replaced by mistake is in `file_history`; `file_restore` puts it back.
- `wait` is at most 55 seconds. Without it, or when the run is not done, use
  `get_run` with its id and `wait`.

## Read the result

- `status` is `succeeded`, or `failed` for a compile error or a failing test.
- `diagnostics` has `file`, `line`, `severity` and `message`. Fix the first
  error first.
- Tests: metrics `tests`, `tests_passed`, `tests_failed`, `tests_skipped`.
  `go.test` adds `coverage`.
- Builds: metrics `outputs`, `errors`, `warnings`; files in `out/` with hashes.

Example of a failing Go test:

```json
{"file":"tool/a_test.go","line":7,"severity":"error","message":"example.com/tool.TestTwice: got 6, want 7"}
```

## Metrics from a program

`cc.build` with `"run": true` runs the program. A line such as
`@@metric answer 42 V` becomes the metric `answer` = 42 V, which studies can
check and sweep.

```sh
sol do crimson.run --json --args '{"project": "P", "operation": "cc.build", "wait": 50, "params": {"dir": "app", "run": true}}'
```

Test case: a program that sums 1/n² for n up to 100000 must report between
1.644924 and 1.644925 (π²/6 less about 1/100000).

## Reproducible builds

`code.reproducible` with `{"dir":"app"}` builds twice in different folders.
`reproducible` is 1 when all outputs are identical. A 0 usually means the build
path or the time is compiled in: try `"different_folder": false` and
`"fixed_date": true` to tell which. It says nothing about other machines.

## When it fails

- `is not available`: a tool is missing; the message says how to install it.
  Do not install it yourself.
- A module or crate is not found: there is no network. Vendor it
  (`go mod vendor`, `cargo vendor`) or ask the owner to.
- `no tests were found`: check `dir`, the file names (`test_*.py`,
  `*_test.go`) and `select` or `run`.
- `there is no file "..." in the project`: `dir` is relative to the project.
