from fractions import Fraction

import numpy as np
from scipy import stats

import crimson_expr as ex
from crimson_out import axis, line, main


# SI units with a name of their own, by the exponents of m, kg, s, A, K, mol, cd, rad.
# None of them involves the last dimension, the decibel.
NAMED = {
    (0, 0, 0, 0, 0, 0, 0, 0): "", (1, 1, -2, 0, 0, 0, 0, 0): "N", (-1, 1, -2, 0, 0, 0, 0, 0): "Pa", (2, 1, -2, 0, 0, 0, 0, 0): "J", (2, 1, -3, 0, 0, 0, 0, 0): "W",
    (0, 0, 1, 1, 0, 0, 0, 0): "C", (2, 1, -3, -1, 0, 0, 0, 0): "V", (2, 1, -3, -2, 0, 0, 0, 0): "ohm", (-2, -1, 3, 2, 0, 0, 0, 0): "S",
    (-2, -1, 4, 2, 0, 0, 0, 0): "F", (2, 1, -2, -2, 0, 0, 0, 0): "H", (2, 1, -2, -1, 0, 0, 0, 0): "Wb", (0, 1, -2, -1, 0, 0, 0, 0): "T",
}
NAMED = {k + (0,) * (len(ex.BASE) - len(k)): v for k, v in NAMED.items()}


def run(p, out):
    left, right = ex.split_equation(p["expression"])
    expr = left if right is None else right
    label = left if right is not None else "result"
    qs = p["resolved"]
    names = [q["name"] for q in qs]
    for n in names:
        ex.check_name(n)
    if len(set(names)) != len(names):
        raise ex.ExprError("two quantities have the same name")
    fn = ex.Function(expr, set(names))
    unused = [n for n in names if n not in ex.names_in(fn.tree)]
    if unused:
        out.warn(", ".join(unused) + " does not appear in the expression")
    notes = []
    dims = {q["name"]: tuple(Fraction(d) for d in q["dim"]) for q in qs}
    dim = ex.dimension(fn.tree, dims, notes)
    for n in notes:
        out.assume(n)
    want = p.get("scale")
    if want:
        target = tuple(Fraction(d) for d in want["dim"])
        if target[:ex.ANGLE] + target[ex.ANGLE + 1:] != dim[:ex.ANGLE] + dim[ex.ANGLE + 1:]:
            raise ex.ExprError(f"the result is in {ex.dim_text(dim)}, which cannot be shown in {want['unit']} ({ex.dim_text(target)})")
        if target[ex.ANGLE] != dim[ex.ANGLE]:
            out.warn(f"the result is in {ex.dim_text(dim)} and is shown in {want['unit']}: angles count as plain numbers, so check whether a factor of 2*pi is missing")
        unit, k, offset = want["unit"], want["factor"], want["offset"]
    else:
        unit, k, offset = NAMED.get(tuple(int(d) if d.denominator == 1 else None for d in dim), ex.dim_text(dim)), 1.0, 0.0
    x = np.array([q["value"] for q in qs])
    u = np.array([q["u"] for q in qs])

    def f(v):
        return (np.asarray(fn(dict(zip(names, v))), dtype=float) - offset) / k

    y = float(f(x))
    if not np.isfinite(y):
        raise ex.ExprError("the expression is not finite at the given values")
    # Sensitivities by central differences with one Richardson step.
    c = np.zeros(len(x))
    for i in range(len(x)):
        if names[i] in unused:
            continue
        h = max(1e-4 * abs(x[i]), 1e-2 * u[i]) or 1e-6
        def slope(h):
            e = np.zeros(len(x))
            e[i] = h
            return float(f(x + e) - f(x - e)) / (2 * h)
        c[i] = (4 * slope(h / 2) - slope(h)) / 3
    if not np.isfinite(c).all():
        raise ex.ExprError(f"the result has no finite sensitivity to {names[int(np.argmin(np.isfinite(c)))]!r}")
    R = np.eye(len(x))
    for r in p["correlations"]:
        if r["a"] not in names or r["b"] not in names or r["a"] == r["b"]:
            raise ex.ExprError("a correlation must name two different quantities")
        i, j = names.index(r["a"]), names.index(r["b"])
        R[i, j] = R[j, i] = r["r"]
    if np.linalg.eigvalsh(R).min() < -1e-12:
        raise ex.ExprError("the correlations contradict each other (the matrix is not positive semi-definite)")
    part = c * u
    var = float(part @ R @ part)
    uc = np.sqrt(max(var, 0))
    dof = np.array([q["dof"] or np.inf for q in qs])
    plain = np.allclose(R, np.eye(len(x)))
    with np.errstate(all="ignore"):
        den = np.sum(np.where(np.isfinite(dof), part ** 4 / dof, 0))
    eff = uc ** 4 / den if den > 0 and plain else np.inf
    if den > 0 and not plain:
        out.warn("effective degrees of freedom are not defined for correlated quantities; a normal coverage factor was used")
    level = p["confidence"] / 100
    kp = float(stats.t.ppf(0.5 + level / 2, eff) if np.isfinite(eff) else stats.norm.ppf(0.5 + level / 2))
    out.metric("value", y, unit, f"{label} at the given values")
    out.metric("standard_uncertainty", uc, unit, "combined standard uncertainty (GUM, first order)")
    out.metric("expanded_uncertainty", kp * uc, unit, f"expanded uncertainty for {p['confidence']:g} % coverage")
    out.metric("coverage_factor", kp, "", "coverage factor k")
    if y:
        out.metric("relative_uncertainty", 100 * uc / abs(y), "%", "standard uncertainty over the value")
    if np.isfinite(eff):
        out.metric("effective_dof", eff, "", "effective degrees of freedom (Welch-Satterthwaite)")
    rows = []
    for i, q in enumerate(qs):
        rows.append([q["name"], q["text"], u[i] / q["factor"], q["unit"], q["distribution"], c[i], part[i], 100 * part[i] ** 2 / np.sum(part ** 2) if uc else None])
    out.table("Uncertainty budget", ["quantity", "value", "standard uncertainty", "unit", "distribution", "sensitivity (SI input)", ("contribution", unit), ("share of variance", "%")], rows)
    if uc:
        order = np.argsort(-np.abs(part))
        out.metric("largest_share", 100 * part[order[0]] ** 2 / np.sum(part ** 2), "%", "share of the variance from the largest contributor")
        out.text_metric("largest_contributor", names[order[0]], "quantity that contributes most")
    if p["samples"] and (u > 0).any():
        monte_carlo(p, out, qs, names, x, u, R, plain, f, y, uc, kp, unit, label, level)


def monte_carlo(p, out, qs, names, x, u, R, plain, f, y, uc, kp, unit, label, level):
    """GUM Supplement 1: propagate the distributions themselves."""
    n = p["samples"]
    rng = np.random.default_rng(p["seed"])
    if not plain and any(q["distribution"] != "normal" or q["dof"] for q in qs if any(abs(R[names.index(q["name"])] - np.eye(len(x))[names.index(q["name"])]) > 0)):
        raise ex.ExprError("correlated quantities must be normal without degrees of freedom for the Monte Carlo check")
    if plain:
        z = None
    else:
        w, V = np.linalg.eigh(R)
        z = (V * np.sqrt(np.clip(w, 0, None))) @ rng.standard_normal((len(x), n))
    draws = []
    for i, q in enumerate(qs):
        if u[i] == 0:
            draws.append(np.full(n, x[i]))
        elif z is not None and np.abs(R[i]).sum() > 1:
            draws.append(x[i] + u[i] * z[i])
        elif q["distribution"] == "uniform":
            draws.append(x[i] + u[i] * np.sqrt(3) * rng.uniform(-1, 1, n))
        elif q["distribution"] == "triangular":
            draws.append(x[i] + u[i] * np.sqrt(6) * rng.triangular(-1, 0, 1, n))
        elif q["dof"]:
            draws.append(x[i] + u[i] * rng.standard_t(q["dof"], n))
        else:
            draws.append(x[i] + u[i] * rng.standard_normal(n))
    v = np.broadcast_to(f(draws), (n,))
    ok = np.isfinite(v)
    if not ok.all():
        out.warn(f"{100 * (1 - ok.mean()):.2g} % of the Monte Carlo samples gave no finite result and were left out")
        v = v[ok]
        if len(v) < 1000:
            raise ex.ExprError("too few Monte Carlo samples gave a finite result")
    lo, hi = np.percentile(v, [50 - 50 * level, 50 + 50 * level])
    sd = v.std(ddof=1)
    out.metric("mc_mean", v.mean(), unit, "mean of the Monte Carlo samples")
    out.metric("mc_standard_uncertainty", sd, unit, "standard deviation of the Monte Carlo samples")
    out.metric("mc_low", lo, unit, f"lower end of the {100 * level:g} % interval")
    out.metric("mc_high", hi, unit, f"upper end of the {100 * level:g} % interval")
    out.metric("mc_samples", len(v), "", "Monte Carlo samples")
    # GUM Supplement 1, 8.1: agreement within half a unit of the second digit of u.
    digit = 10.0 ** (np.floor(np.log10(uc)) - 1) if uc > 0 else 0
    gap = max(abs(y - kp * uc - lo), abs(y + kp * uc - hi))
    noise = 3 * sd / np.sqrt(len(v)) * 3
    agree = gap <= 0.5 * digit + noise
    out.metric("gum_valid", int(agree), "", "1 when the first-order interval agrees with Monte Carlo to two digits (GUM Supplement 1, clause 8)")
    if not agree:
        out.warn("the first-order interval differs from the Monte Carlo one by more than its second digit: the expression is too curved, or a distribution too far from normal, for the simple formula. Use the Monte Carlo interval")
    count, edges = np.histogram(v, 120, density=True)
    mid = (edges[1:] + edges[:-1]) / 2
    series = [line("Monte Carlo", mid, count)]
    if uc > 0:
        g = np.linspace(edges[0], edges[-1], 400)
        series.append(line("first order (normal)", g, stats.norm.pdf(g, y, uc), "dashed"))
    out.plot(f"Distribution of {label}", axis(label, unit), axis("probability density"), series)
    out.assume("Quantities are independent unless a correlation is given.")


if __name__ == "__main__":
    main(run)
