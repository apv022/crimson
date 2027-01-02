---
name: numerics
description: Do mathematics with real solvers through Crimson. Use for linear systems, eigenvalues and natural frequencies, least squares, ordinary differential equations, roots, definite integrals, symbolic derivatives, integrals and equation solving, and for running Python, Octave or Julia scripts and persistent kernels.
license: AGPL-3.0-only
compatibility: Needs Crimson and Python 3 with NumPy and SciPy; SymPy for symbolic math. Octave, Julia and Maxima are optional.
---

# Numerics

## Choose an operation

| Question | Operation |
| --- | --- |
| Solve A x = b and judge the accuracy | `math.linear` |
| Eigenvalues, modes, natural frequencies from K and M | `math.eigen` |
| Best x for more equations than unknowns | `math.leastsq` |
| Motion or any x' = f(x, t) over time | `math.ode` |
| Where is f(x) = 0, or solve a nonlinear system | `math.roots` |
| A number for an integral over 1 to 3 variables | `math.integrate` |
| An exact derivative, integral or solution | `math.symbolic` |
| Anything else | `script.python`, `script.octave`, `script.julia` (need the owner's approval) |

`sol do crimson.capability --operation math.ode --json` gives the input schema and the metrics.
For curve fits and measured data use the data-analysis skill.

## Commands

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.project_create --json --args '{"name": "demo", "example": "linear-system"}'
sol do crimson.run --json --args '{"project": "demo", "study": "displacements", "wait": 50}'
sol do crimson.run --json --args - <<'EOF'
{"project": "demo", "operation": "math.ode", "wait": 50, "params": {
  "equations": "x'' = -k/m*x - c/m*x'", "initial": {"x": "10 mm"},
  "constants": {"k": "200 N/m", "m": "2 kg", "c": 4}, "end": "1.5 s", "units": {"x": "mm"}}}
EOF
```

JSON that holds a `'` is easiest on standard input, as here.

Expected: `x_end` = -1.42309 mm, `x_dot_max` = 0.062905 (in m/s, shown without a unit).

## Writing expressions

- `+ - * / ^`, parentheses, `sin cos tan asin acos atan atan2 sinh cosh tanh
  exp log ln log10 log2 sqrt cbrt abs sign floor ceil min max erf erfc gamma
  factorial step where`, constants `pi` and `e`. `log` is natural.
- Write every product: `2*x`, not `2x`. Conditions only inside
  `where(x < 1, a, b)`.
- `constants` takes numbers or quantities; quantities become SI. Sweep one
  with `"sweep": {"param": "constants.k", ...}`.
- Matrices: `"4 -2; -2 4"`, entries without spaces inside (`2*k`), or a file.

## Persistent kernels

`kernel_run` keeps variables between calls (`python`, `octave`, `julia`).
The session lives in the running Sol app or server.

```sh
sol do crimson.kernel_run --json --args '{"project": "demo", "language": "python", "code": "x = 20"}'
sol do crimson.kernel_run --json --args '{"project": "demo", "language": "python", "code": "x + 1"}'
```

The second prints 21. The project folder is the working folder and is
writable; there is no network. `kernel_interrupt` stops a cell and keeps the
variables; `kernel_reset` forgets them. Kernel state is not recorded: for a
result that must be repeatable, put the code in a script operation.

## Scripts

Report results so that checks and sweeps can use them:

- Python: `import crimson; crimson.metric("area", 2.0, "m^2"); crimson.plot(t, y, label="y")`
- Octave: `crimson_metric ("area", 2, "m^2"); crimson_plot (t, y, "y")`
- Julia: `Crimson.metric("area", 2.0, "m^2"); Crimson.plot(t, y; label="y")`

Matplotlib and Octave figures are collected on their own. A script sees only
the project files named in `inputs`, at the same relative paths.

## Invariants to check

- `math.linear`: `relative_error_bound` small; a warning appears above a
  condition number of 1e10.
- `math.ode`: `tolerance_change` well below the accuracy you need.
- `math.symbolic`: `check_error` near 0. Set `cross_check` to compare with
  Maxima (`maxima_difference`).

## Known answers

| Input | Result |
| --- | --- |
| `math.linear` a = `4 -2 1; -2 4 -2; 1 -2 4`, b = `11 -16 17` | 1, -2, 3 |
| `math.roots` `cos(x) = x` from 0 to 1 | 0.7390851332151607 |
| `math.integrate` `exp(-x^2)`, `x = -inf .. inf` | 1.772453850905516 |
| `math.symbolic` solve `x^2 + x - 1 = 0` | -1/2 ± sqrt(5)/2 |

## Limits and recovery

- "singular to working precision": there is no unique solution; use
  `math.leastsq` for the smallest one.
- "the solver stopped near t": the solution blows up or is stiff; try
  `"method": "Radau"`.
- "no closed form": use `math.integrate` for a number.
- `math.roots` over an interval can miss two roots closer than 1/4000 of it,
  and from starting values finds one root of possibly many.
- With `"assume": "real"` (the default) complex solutions are left out.
- Only file columns are unitless: matrices and tables are used as they are.
- No sparse matrices, boundary value problems, delay or partial differential
  equations.
