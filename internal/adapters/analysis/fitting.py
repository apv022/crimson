"""Shared by linear regression and curve fitting."""
import re

import numpy as np
from scipy import stats

from crimson_data import finite_pairs, load
from crimson_out import axis, line, write_csv


class Data:
    def __init__(self, p, out, xs=1):
        table = load(p["file"])
        wanted = p.get("x")
        wanted = wanted if isinstance(wanted, list) else ([wanted] if wanted else [])
        numeric = list(table.numeric)
        if not wanted:
            if not numeric:
                raise ValueError("the file has no numeric column")
            wanted = numeric[:1]
        self.x = [table.column(c, "x column") for c in wanted]
        if p.get("y"):
            self.yname, self.yunit, y = table.column(p["y"], "y column")
        else:
            rest = [n for n in numeric if n not in [c[0] for c in self.x]]
            if not rest:
                raise ValueError("the file needs a second numeric column for y")
            self.yname, self.yunit, y = table.column(rest[0])
        if p.get("sigma_column"):
            _, su, s = table.column(p["sigma_column"], "uncertainty column")
            if su and self.yunit and su != self.yunit:
                raise ValueError(f"the uncertainty column is in {su} but y is in {self.yunit}")
        elif p.get("sigma"):
            s = np.full(len(y), float(p["sigma"]))
        else:
            s = None
        arrays = [c[2] for c in self.x] + [y] + ([s] if s is not None else [])
        arrays, gone = finite_pairs(*arrays)
        if gone:
            out.warn(f"{gone} row(s) with a missing value were left out")
        self.X, self.y = arrays[:len(self.x)], arrays[len(self.x)]
        self.s = arrays[-1] if s is not None else None
        if self.s is not None and not (self.s > 0).all():
            raise ValueError("every uncertainty must be greater than zero")
        self.n = len(self.y)
        if self.n < 2:
            raise ValueError("there are fewer than two complete rows")


def metric_name(name):
    return re.sub(r"\W+", "_", name, flags=re.ASCII).strip("_") or "p"


def summary(d, out, names, units, values, cov, fitted, p, scaled):
    """Parameters with uncertainties, goodness of fit and residuals."""
    k, dof = len(values), d.n - len(values)
    r = d.y - fitted
    w = 1 / d.s if d.s is not None else np.ones(d.n)
    chi2 = float(np.sum((r * w) ** 2))
    se = np.sqrt(np.diag(cov))
    level = p["confidence"] / 100
    t = stats.t.ppf(0.5 + level / 2, dof) if scaled and dof > 0 else stats.norm.ppf(0.5 + level / 2)
    rows = []
    for n, u, v, e in zip(names, units, values, se):
        key = metric_name(n)
        out.metric(key, v, u, f"fitted {n}")
        out.metric(key + "_se", e, u, f"standard uncertainty of {n}")
        rows.append([n, u, v, e, v - t * e, v + t * e, 100 * e / abs(v) if v else None])
    out.table("Parameters", ["parameter", "unit", "value", "standard uncertainty", f"{p['confidence']:g} % from", f"{p['confidence']:g} % to", ("relative uncertainty", "%")], rows)
    if k > 1:
        with np.errstate(all="ignore"):
            c = cov / np.outer(se, se)
        out.table("Correlation of the parameters", ["parameter", *names], [[n, *c[i]] for i, n in enumerate(names)])
        off = np.abs(c - np.eye(k)).max()
        if np.isfinite(off) and off > 0.99:
            out.warn(f"two parameters are strongly correlated ({off:.4f}): the data hardly tell them apart")
    out.metric("points", d.n, "", "points used")
    out.metric("degrees_of_freedom", dof, "", "points minus parameters")
    mean = np.average(d.y, weights=w ** 2)
    tot = float(np.sum(((d.y - mean) * w) ** 2))
    if tot > 0:
        out.metric("r_squared", 1 - chi2 / tot, "", "part of the variance explained by the fit (weighted when uncertainties are given)")
    out.metric("rms_residual", np.sqrt(np.mean(r ** 2)), d.yunit, "root mean square residual")
    if dof > 0:
        out.metric("residual_std", np.sqrt(np.sum(r ** 2) / dof), d.yunit, "residual standard deviation")
        if d.s is not None:
            out.metric("reduced_chi_squared", chi2 / dof, "", "about 1 when the given uncertainties describe the scatter")
            pv = float(stats.chi2.sf(chi2, dof))
            out.metric("chi_squared_p", pv, "", "probability of a chi-squared at least this large")
            if not scaled and pv < 0.001:
                out.warn("the points scatter more than their uncertainties allow: the model or the uncertainties are off")
    if scaled:
        out.assume("Parameter uncertainties come from the scatter about the fit, taking errors in y as independent and equal" + (" up to the given weights." if d.s is not None else "."))
    else:
        out.assume("Parameter uncertainties come from the given standard uncertainties of y, taken as independent.")
    out.assume("Errors in x are neglected.")
    return r, se, t


def plots(d, out, r, curve, t, title):
    """Data with the fit and its confidence band, and residuals."""
    xn, xu, _ = d.x[0]
    if len(d.x) == 1:
        x = d.X[0]
        span = x.max() - x.min() or 1.0
        g = np.linspace(x.min() - 0.02 * span, x.max() + 0.02 * span, 500)
        if x.min() > 0 and g[0] <= 0:
            g = np.linspace(x.min(), x.max(), 500)
        f, e = curve(g)
        series = [line("data", x, d.y, "points"), line("fit", g, f)]
        if e is not None and np.isfinite(e).all():
            series += [line("confidence band, lower", g, f - t * e, "dashed"), line("confidence band, upper", g, f + t * e, "dashed")]
        out.plot(title, axis(xn, xu), axis(d.yname, d.yunit), series)
        out.plot("Residuals", axis(xn, xu), axis("measured minus fitted", d.yunit), [line("residual", x, r, "points")])
    else:
        fit = d.y - r
        lo, hi = min(d.y.min(), fit.min()), max(d.y.max(), fit.max())
        out.plot("Measured against fitted", axis("fitted", d.yunit), axis("measured", d.yunit), [line("data", fit, d.y, "points"), line("equal", [lo, hi], [lo, hi], "dashed")])
        out.plot("Residuals", axis("fitted", d.yunit), axis("measured minus fitted", d.yunit), [line("residual", fit, r, "points")])
    heads = [f"{n} [{u}]" if u else n for n, u, _ in d.x] + [f"{d.yname} [{d.yunit}]" if d.yunit else d.yname, "fitted", "residual"]
    write_csv("fit.csv", heads, [*d.X, d.y, d.y - r, r])


def ratio(y, x, power=1):
    """Text of the unit y/x^power, in the grammar of internal/units, where a
    slash divides by the next symbol only."""
    if not x:
        return y
    if "(" in x:
        return ""  # leave it unlabelled rather than get it wrong
    out, sign = y or "1", "/"
    for part in re.split(r"([*/ ])", x.replace("\u00b7", "*")):
        if part == "/":
            sign = "*"
        elif part.strip() and part != "*":
            out += (sign + part) * power
            sign = "/"
    return out
