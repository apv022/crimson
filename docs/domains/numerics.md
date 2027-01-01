# Numerics, scripts and kernels

Code: `internal/adapters/numerics`, `internal/adapters/kernels`,
`internal/adapters/langkit` (helpers for user code) and
`internal/adapters/pylib` (expression parser, table reader, result builder).
Example: `examples/linear-system`. Skill: `skills/numerics`.

## Operations

| Operation | Needs | Risk | What it does |
| --- | --- | --- | --- |
| `math.linear` | NumPy, SciPy | safe | Dense A x = b by Cholesky, LU or QR; residual, condition number, error bound, determinant; several right-hand sides |
| `math.leastsq` | NumPy, SciPy | safe | Overdetermined or rank-deficient A x = b by SVD, standard errors, optional x >= 0 |
| `math.eigen` | NumPy, SciPy | safe | A v = lambda v and A v = lambda B v; natural frequencies from K and M |
| `math.ode` | NumPy, SciPy | safe | Typed equations up to fourth order, RK45, DOP853, RK23, Radau, BDF or LSODA, stop condition, extra outputs, a second run with tighter tolerances |
| `math.roots` | NumPy, SciPy | safe | All sign-changing and touching roots in an interval, or one solution of a system |
| `math.integrate` | NumPy, SciPy | safe | Adaptive quadrature over 1 to 3 variables, limits may depend on outer variables or be infinite |
| `math.symbolic` | SymPy, mpmath | safe | Differentiate, integrate, solve, simplify, expand, factor; checked numerically, optionally solved again by Maxima |
| `script.python` | Python 3 | code | Run a script; metrics, plots, matplotlib figures, files |
| `script.octave` | Octave | code | The same for Octave (`octave-cli`) |
| `script.julia` | Julia | code | The same for Julia |

Size limits: 5000 unknowns, 3000 by 3000 eigenproblems, 200 states.

## Why the math operations are safe

An expression is parsed with Python's `ast` module and every node is checked
against an allowlist: numbers, declared names, arithmetic, listed functions,
and comparisons inside `where()`. The checked tree is walked to compute with
NumPy, to build SymPy objects, or to write Maxima input with renamed
variables. Python's `eval` and SymPy's `parse_expr` and `sympify` never see
the text. Exact powers and factorials above 1000 are refused, and symbolic
runs stop after five minutes. Tables are read as data.

Scripts do run user code and are `code` risk, which agents need approval for.
They run in the sandbox without network and see only the inputs they name.

## Kernels

Python, Octave and Julia sessions run in the sandbox: a private scratch folder
is the home, the project is mounted writable and is the working folder, and
there is no network. Cells travel through files; Python and Julia read
requests on a separate descriptor so that user code cannot take them.

- An interrupt sends SIGINT to the interpreter. If the cell ignores it for 10
  seconds the session ends and says that its variables are lost.
- Figures made only of lines and points become charts. Others are PNG
  pictures: `View.file` then holds a `data:image/png;base64,` address, because
  a cell has no run folder.
- `exit`, a crash or a reset ends the session; the next cell starts a new one.
- Printed output beyond 1 MB per cell is dropped.
- A kernel can write anywhere in the project except `.git` and `runs`, which it
  can only read. In a project without a repository it can create one.
- There is no memory limit per kernel.

## Not supported

Sparse or iterative solvers, boundary value problems, delay, stochastic or
partial differential equations, symbolic differential equations and matrices,
Julia packages beyond the standard library (none are installed by Crimson),
Jupyter kernels, keyboard input in scripts or kernels.

Octave figures need gnuplot. Without it use `crimson_plot`. Plots.jl and Makie
should work through their PNG output but were not tested; only a figure-free
Julia install was available.

## Tested with

Ubuntu 24.04: Python 3.12 with NumPy 1.26.4, SciPy 1.11.4, SymPy 1.12,
matplotlib 3.6.3; Octave 8.4.0 with gnuplot 6.0; Julia 1.13.6 (conda-forge);
Maxima 5.46.0; bubblewrap. References: closed formulas, and for the stiff Van
der Pol problem the value of the Bari IVP test set.

| Tool | Licence | Ubuntu | Arch |
| --- | --- | --- | --- |
| NumPy, SciPy, SymPy | BSD-3-Clause | `sudo apt install python3-numpy python3-scipy python3-sympy` | `sudo pacman -S python-numpy python-scipy python-sympy` |
| matplotlib | PSF-based | `sudo apt install python3-matplotlib` | `sudo pacman -S python-matplotlib` |
| Octave | GPL-3.0-or-later | `sudo apt install octave gnuplot-nox` | `sudo pacman -S octave gnuplot` |
| Maxima | GPL-2.0-or-later | `sudo apt install maxima` | `sudo pacman -S maxima` |
| Julia | MIT | not packaged; julialang.org or conda-forge | `sudo pacman -S julia` |

The Arch commands were not run. With juliaup, set `CRIMSON_JULIA` to the real
program: its launcher needs a home folder that the sandbox does not provide.

Upstream: [scipy.linalg](https://docs.scipy.org/doc/scipy/reference/linalg.html),
[solve_ivp](https://docs.scipy.org/doc/scipy/reference/generated/scipy.integrate.solve_ivp.html),
[SymPy parsing warning](https://docs.sympy.org/latest/modules/parsing.html),
[Octave options](https://docs.octave.org/latest/Command-Line-Options.html),
[Julia options](https://docs.julialang.org/en/v1/manual/command-line-interface/),
[Maxima options](https://maxima.sourceforge.io/docs/manual/Command_002dline-options.html).

## What was hardened against quiet errors

- `math.ode` takes at least 1000 steps over the time span, so a pulse longer
  than a thousandth of it is seen. A stop expression that is zero at the start
  counts from the moment it leaves zero.
- `math.integrate` integrates a one-variable integral a second time in about
  100 pieces. If the first pass missed a peak, the second value is used and a
  warning says so. Double and triple integrals get a single pass.
- `math.roots` accepts a solution only if a tiny step would remove what is left
  of the equations, whatever their units, and ignores sign changes across jumps.
