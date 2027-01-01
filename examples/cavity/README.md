# Lid-driven cavity and channel flow

Laminar flow solved with OpenFOAM and checked against published and exact
solutions. Needs `openfoam` (see `crimson doctor`). No study needs more than
about half a minute on four cores.

| Study | What it shows |
| --- | --- |
| `re-100`, `re-400`, `re-1000` | Steady flow in a square box with a sliding lid: speed with velocity arrows, pressure, streamfunction, centreline profiles against the benchmark, residual history, VTK files |
| `grid-convergence` | 32, 64 and 128 cells per side at Re 100: observed order and extrapolated value |
| `start-up` | The same flow followed in time from rest |
| `schemes` | Upwind, linear-upwind and central convection at Re 1000 on a coarse grid |
| `channel` | Water between plates 1 mm apart at 20 mm/s: exact profile and pressure drop |
| `channel-convergence` | The pressure drop on 10, 20 and 40 cells |
| `step` | Runs the case folder `cases/step` as it is. Agents need the owner's approval for this one |

## Reference values

**Ghia.** U. Ghia, K. N. Ghia and C. T. Shin, *High-Re solutions for
incompressible flow using the Navier-Stokes equations and a multigrid method*,
J. Comput. Phys. 48 (1982) 387-411: Table I (u on the vertical centreline),
Table II (v on the horizontal centreline) and Table V (vortex centre), on a
129 x 129 grid. The values come from the machine-read text of a
[scan of the paper](http://ftp.demec.ufpr.br/CFD/bibliografia/Ghia_Ghia_Shin_1982.pdf)
and were compared with an independent transcription
([u](https://gist.github.com/ivan-pi/3e9326d18a366ffe6a8e5bfda6353219),
[v](https://gist.github.com/ivan-pi/caa6c6737d36a9140fbcf2ea59c78b3c)). Three
entries of Table II need a note:

- Re 400, x = 0.9063 is printed as -0.23827, which cannot lie on the curve
  between its neighbours -0.44993 and -0.22847. It is left out; this solver
  gives -0.388 there.
- Re 1000, x = 0.9063: -0.51550 as in the paper (and quoted by Marchi et al.);
  the transcription has -0.51500.
- Re 400, x = 0.5: 0.05188 as in the paper; the transcription has 0.05186.

**Marchi.** C. H. Marchi, R. Suero and L. K. Araki, *The lid-driven square
cavity flow: numerical solution with a 1024 x 1024 grid*,
[J. Braz. Soc. Mech. Sci. Eng. 31 (2009) 186-198](https://www.scielo.br/j/jbsmse/a/XLCc5LvzmPJTtLCmYYXbkKb/?format=pdf&lang=en).
Its estimated numerical errors are below 1e-4, so it is the stricter
reference for the extremes and the vortex strength.

**Channel.** Exact solution between parallel plates: u/U = 6 (y/H)(1 - y/H),
dp/dx = 12 mu U / H^2 = 240 Pa/m for these numbers, f Re = 96 on the hydraulic
diameter 2H.

## Tolerances

- u against Ghia: 0.01, which is 1 % of the lid speed.
- v against Ghia: 0.015 at Re 100 and 400, 0.02 at Re 1000. Ghia's table has
  its own grid error: an independent streamfunction-vorticity solution (96 and
  192 cells, extrapolated) differs from it by up to 0.009, 0.006 and 0.018 at
  Re 100, 400 and 1000. At Re 1000 a finer grid therefore moves away from Ghia
  (0.0134 with 128 cells, 0.0169 with 256) while it moves towards Marchi. A
  limit of 0.015 there would reject the better answer.
- Extremes and vortex strength against Marchi: 2 % on these grids, and 0.5 %
  for the extrapolated value of the grid study.

Measured with OpenFOAM 1912 (2412 gives the same digits shown here):

| Re | cells | largest u error (Ghia) | largest v error (Ghia) | vortex strength (Marchi) |
| --- | --- | --- | --- | --- |
| 100 | 64 x 64 | 0.0034 | 0.0093 | -0.10310 (-0.10352) |
| 400 | 128 x 128 | 0.0011 | 0.0053 | -0.11344 (-0.11399) |
| 1000 | 128 x 128 | 0.0031 | 0.0134 | -0.11741 (-0.11894) |

The grid study gives order 1.996 and extrapolates the smallest centreline u to
-0.21405; Marchi et al. have -0.2140417.

The channel's pressure gradient is 238.8 Pa/m on 20 cells. That is not solver
noise: on a uniform grid the discrete equations have the exact answer
240 / (1 + 2/n^2), and the run matches it to six digits.

## Limits

- Two-dimensional and laminar. A real cavity with end walls is
  three-dimensional.
- The lid speed jumps to zero at the top corners. The exact pressure is
  unbounded there, so the largest pressure grows as the grid is refined.
- `cases/step` has no reference solution. It shows how to run a case, not a
  validated result.
