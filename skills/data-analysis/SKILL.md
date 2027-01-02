---
name: data-analysis
description: Analyse measured data through Crimson. Use to describe CSV or JSON tables, draw histograms and test normality, fit lines, polynomials, planes or a typed nonlinear model with parameter uncertainties, propagate measurement uncertainty with units (GUM and Monte Carlo), and minimise or maximise a formula under constraints.
license: AGPL-3.0-only
compatibility: Needs Crimson and Python 3 with NumPy and SciPy.
---

# Data analysis

## Choose an operation

| Question | Operation |
| --- | --- |
| What is in this file | `data.describe` |
| How is one column distributed | `data.histogram` |
| Line, polynomial or plane through points | `data.regression` |
| Fit a formula such as `a*exp(-x/tau) + c` | `data.fit` |
| How uncertain is a computed quantity | `data.uncertainty` |
| Best values for a formula | `data.optimise` |

`sol do crimson.capability --operation data.fit --json` gives the input schema and the metrics.

## Commands

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.project_create --json --args '{"name": "demo", "example": "curve-fit"}'
sol do crimson.run --json --args '{"project": "demo", "study": "calibration-line", "wait": 50}'
sol do crimson.run --json --args '{"project": "demo", "study": "adsorption-fit", "wait": 50}'
sol do crimson.run --json --args '{"project": "demo", "operation": "data.uncertainty", "wait": 50, "params": {
  "expression": "P = V^2/R", "unit": "mW", "quantities": [
    {"name": "V", "value": "12 V", "uncertainty": "60 mV"},
    {"name": "R", "value": "1 kOhm", "uncertainty": "2 %", "distribution": "expanded"}]}}'
sol do crimson.run --json --args '{"project": "demo", "operation": "data.fit", "wait": 50, "params": {
  "file": "data/misra1a.csv", "x": "pressure", "y": "volume", "model": "b1*(1 - exp(-b2*x))",
  "parameters": [{"name": "b1", "start": 500}, {"name": "b2", "start": 0.0001}]}}'
```

## Known answers

| Input | Result |
| --- | --- |
| `calibration-line` (NIST Norris) | `slope` 1.00211681802 ± 0.00042979684820 |
| `adsorption-fit` (NIST Misra1a) | `b1` 238.94212918 ± 2.7070075241 |
| The power example above | 144 mW, `standard_uncertainty` 2.0365 mW |
| `data.optimise` with its defaults (Rosenbrock) | x = 1, y = 1, objective 0 |

## Files

CSV with `,`, `;`, tab or spaces; `#` and `%` lines are skipped; units go in the
header, as in `time [s]`. JSON may be a list of records or an object of
equally long lists. Columns are named, or numbered from 1. File values are
used in the file's own units.

## Getting uncertainties right

- With known measurement errors give `sigma` or `sigma_column` (standard
  uncertainties). They are taken at face value, and `reduced_chi_squared`
  should be near 1. Set `absolute` to false when they are only weights.
- Without them the scatter about the fit sets the size, which assumes the
  model is right.
- `data.uncertainty`: `uncertainty` is one standard deviation unless
  `distribution` says `expanded` (divided by `k`), `uniform` or `triangular`
  (half width). Percentages are of the value.
- Fitted parameters are correlated. Take the number from the correlation
  table and pass it in `correlations` when you combine them.
- `gum_valid` 0 means the first-order formula is not good enough: report
  `mc_low` and `mc_high`.

## Limits and recovery

- "do not determine all parameters": the model has redundant parameters, as
  in `a*b*x`. Fix one under `constants`.
- A fit without starting values tries 60 fixed starting points. Check the
  plot, and give `parameters` with `start` when it looks wrong.
- "units do not match": the formula adds different quantities. A result in
  rad/s shown in Hz raises a warning about 2 pi instead.
- `data.optimise` searches a box you give; a warning says when the best value
  sits at its edge. It is not a proof of a global optimum.
- Errors in x, correlated errors in y and robust fits are not supported.
