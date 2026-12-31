# Curve fit: calibration line and a nonlinear model

| Study | Shows | Reference |
| --- | --- | --- |
| calibration-line | `data.regression`, a straight line through 36 points | NIST Norris, certified values |
| adsorption-fit | `data.fit`, volume = b1 (1 - exp(-b2 pressure)) | NIST Misra1a, certified values |
| read-off | `data.uncertainty`, the reference value behind a reading of 500 | inverse regression formula |

**Data.** Both sets are from the NIST Statistical Reference Datasets
(https://www.itl.nist.gov/div898/strd/), a work of the US government that is
free to use. NIST certifies the coefficients, their standard deviations and
the residual standard deviation to 10 or more digits.

**Read-off.** x = (reading - b0)/b1. The two coefficients are strongly
correlated (-0.774, in the correlation table of the calibration run), so
leaving the correlation out would be wrong. With it, the first-order formula
equals s/b1 sqrt(1 + 1/n + (x - mean x)^2/Sxx) = 0.89576, and Monte Carlo
agrees.

**Limits.** Errors in x are neglected and errors in y are taken as independent
and equal. Uncertainties of the nonlinear fit are linearised at the best fit.
The read-off study holds copies of the regression results; run the
calibration first and update them if you change the data.
