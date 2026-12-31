# Data analysis

Code: `internal/adapters/analysis`. Example: `examples/curve-fit`. Skill:
`skills/data-analysis`. All operations are safe and need Python 3 with NumPy
and SciPy.

## Operations

| Operation | What it does |
| --- | --- |
| `data.describe` | Statistics, missing values, correlations and plots of a CSV or JSON table |
| `data.histogram` | Bins, normal curve, probability plot, normality test, standard error |
| `data.regression` | Line, polynomial up to degree 12 or multiple regression, weighted or not: standard uncertainties, confidence intervals and band, R squared, reduced chi-squared, residuals |
| `data.fit` | A typed model fitted by bounded least squares from given or automatic starting points, with the same report |
| `data.uncertainty` | A formula of quantities with units: sensitivities, budget, combined and expanded uncertainty (GUM), correlations, degrees of freedom, and Monte Carlo (GUM Supplement 1) |
| `data.optimise` | Minimum or maximum of a formula in up to 30 bounded variables, with equality and inequality constraints |

Formulas use the safe expression parser described in
[numerics.md](numerics.md).

## Conventions

- Given uncertainties are taken at face value (SciPy's `absolute_sigma=True`)
  unless `absolute` is false. Without them the scatter sets the size.
- A percentage uncertainty is relative to the value. A percentage of a
  temperature in degC or degF is refused as ambiguous.
- `data.uncertainty` checks dimensions: adding volts to ohms is an error.
  Angles count as plain numbers, with a warning when a result in rad/s is
  shown in Hz.
- `gum_valid` compares both methods to two significant digits of the standard
  uncertainty, with an allowance for Monte Carlo noise.
- Random numbers use a fixed seed, so runs repeat exactly with the same NumPy
  version.
- Files are limited to 200 MB. Values are used in the units of the file.

## Not supported

Errors in x, correlated errors in y, robust regression, time series models,
hypothesis tests other than normality, databases, spreadsheets (export CSV),
Monte Carlo with correlated quantities that are not normal, integer or
discrete variables. The search of `data.optimise` covers the whole box but
does not prove a global optimum.

## Tested with

Python 3.12, NumPy 1.26.4, SciPy 1.11.4 on Ubuntu 24.04. References: the NIST
Statistical Reference Datasets Norris (agreement to 1e-10 or better) and
Misra1a (all certified digits shown in the tests, from NIST's first starting
point and from none), and closed formulas for the rest. The NIST values were
entered by hand; the agreement to 10 digits or more confirms them.

Install: `sudo apt install python3-numpy python3-scipy` or
`sudo pacman -S python-numpy python-scipy` (Arch not run). Upstream:
[scipy.optimize](https://docs.scipy.org/doc/scipy/reference/optimize.html),
[NIST StRD](https://www.itl.nist.gov/div898/strd/),
[GUM and its supplements](https://www.bipm.org/en/committees/jc/jcgm/publications).
