import numpy as np
from scipy import optimize

import crimson_expr as ex
import fitting
from crimson_out import main


def run(p, out):
    d = fitting.Data(p, out)
    consts = p["constants"]
    var = ex.check_name(p["variable"])
    model = p["model"]
    left, right = ex.split_equation(model)
    if right is not None:
        ex.check_name(left)
        model = right
    fn = ex.Function(model)
    names = [n for n in fn.names if n != var and n not in consts]
    if var not in fn.names:
        raise ex.ExprError(f"the model does not contain the variable {var!r}")
    if not names:
        raise ex.ExprError("the model has no parameter to fit")
    if d.n < len(names) or (d.n == len(names) and d.s is None):
        raise ValueError(f"{d.n} points cannot determine {len(names)} parameters and their uncertainty")
    start, lower, upper = {}, {}, {}
    for q in p["parameters"]:
        n = q["name"]
        if n not in names:
            raise ex.ExprError(f"{n!r} is not a parameter of the model (parameters: {', '.join(names)})")
        if q.get("start") is not None:
            start[n] = q["start"]
        lower[n] = q["min"] if q.get("min") is not None else -np.inf
        upper[n] = q["max"] if q.get("max") is not None else np.inf
        if not lower[n] < upper[n]:
            raise ex.ExprError(f"{n}: the minimum must be below the maximum")
    lo = np.array([lower.get(n, -np.inf) for n in names])
    hi = np.array([upper.get(n, np.inf) for n in names])
    w = 1 / d.s if d.s is not None else np.ones(d.n)
    ysc = np.sqrt(np.mean((d.y * w) ** 2)) or 1.0

    def f(q, x):
        env = dict(consts)
        env.update(zip(names, q))
        env[var] = x
        return np.broadcast_to(np.asarray(fn(env), dtype=float), np.shape(x))

    def res(q):
        r = (d.y - f(q, d.X[0])) * w / ysc
        return np.where(np.isfinite(r), r, 1e6)

    def slopes(x, q):
        """Derivatives by the parameters, from central differences with one Richardson step."""
        J = np.empty((len(np.atleast_1d(x)), len(q)))
        for i in range(len(q)):
            h = 1e-4 * abs(q[i]) if q[i] else 1e-6
            e = np.zeros(len(q))
            e[i] = h
            a = (f(q + e, x) - f(q - e, x)) / (2 * h)
            b = (f(q + e / 2, x) - f(q - e / 2, x)) / h
            J[:, i] = (4 * b - a) / 3
        return J

    def jac(q):
        J = -slopes(d.X[0], q) * w[:, None] / ysc
        return np.where(np.isfinite(J), J, 0.0)

    # Starting points: what was given, then a spread of sizes and signs, always the same ones.
    rng = np.random.default_rng(12345)
    guesses = [np.array([start.get(n, 1.0) for n in names])]
    if len(start) < len(names) or p["restarts"]:
        xs, ys = np.abs(d.X[0]), np.abs(d.y)
        sizes = [v for v in (xs.max(), 1 / xs.max() if xs.max() else 1, ys.max(), np.mean(ys), 1.0, d.y.max() - d.y.min()) if v > 0 and np.isfinite(v)]
        for _ in range(p["restarts"] or 60):
            g = np.array([start[n] * rng.uniform(0.5, 1.5) if n in start else rng.choice(sizes) * 10 ** rng.uniform(-1, 1) * rng.choice([1, 1, 1, -1]) for n in names])
            guesses.append(g)
    best, tried = None, 0
    for g in guesses:
        g = np.clip(g, np.where(np.isfinite(lo), lo + 1e-9 * np.maximum(1e-9, np.abs(lo)), lo), np.where(np.isfinite(hi), hi - 1e-9 * np.maximum(1e-9, np.abs(hi)), hi))
        if not np.isfinite(f(g, d.X[0])).all():
            continue
        tried += 1
        try:
            s = optimize.least_squares(res, g, jac=jac, bounds=(lo, hi), x_scale="jac", method="trf", ftol=1e-15, xtol=1e-15, gtol=1e-15, max_nfev=2000)
        except (ValueError, np.linalg.LinAlgError):
            continue
        if np.isfinite(s.cost) and (best is None or s.cost < best.cost * (1 - 1e-9)):
            best = s
    if best is None:
        raise ex.ExprError("the model is not finite at any starting point; give starting values")
    q = best.x
    if not np.isfinite(f(q, d.X[0])).all():
        raise ex.ExprError("the best parameters found leave the model undefined at some points")

    J = slopes(d.X[0], q) * w[:, None]
    if not np.isfinite(J).all():
        raise ex.ExprError("the model has no finite slope at the best parameters")
    scale = np.linalg.norm(J, axis=0)
    if (scale == 0).any():
        raise ex.ExprError(f"the data do not determine {names[int(np.argmin(scale))]!r}: the model does not depend on it at the best fit")
    U, s, Vt = np.linalg.svd(J / scale, full_matrices=False)
    if s[-1] < 1e-10 * s[0]:
        raise ex.ExprError("the data do not determine all parameters: some combination of them leaves the fit unchanged. Fix one as a constant")
    dof = d.n - len(q)
    scaled = d.s is None or not p["absolute"]
    if scaled and dof == 0:
        raise ValueError("no degrees of freedom are left to estimate the scatter")
    r = d.y - f(q, d.X[0])
    cov = (Vt.T / s ** 2) @ Vt / np.outer(scale, scale) * (np.sum((r * w) ** 2) / dof if scaled else 1.0)
    units = [p["units"].get(n, {}).get("unit", "") for n in names]
    _, se, t = fitting.summary(d, out, names, units, q, cov, f(q, d.X[0]), p, scaled)
    out.metric("starts", tried, "", "starting points tried")
    held = [n for n, v, a, b in zip(names, q, lo, hi) if v - a < 1e-6 * max(1e-12, abs(a)) or b - v < 1e-6 * max(1e-12, abs(b))]
    if held:
        out.warn(f"{', '.join(held)} ended at a bound, so its uncertainty is not meaningful")
    if (se > np.abs(q)).any():
        out.warn("the uncertainty of " + ", ".join(n for n, a, b in zip(names, se, q) if a > abs(b)) + " is larger than its value")
    out.assume("Uncertainties are linearised about the best fit. x and y are used in the units of the file.")

    def curve(g):
        G = slopes(g, q)
        return f(q, g), np.sqrt(np.maximum(np.einsum("ij,jk,ik->i", G, cov, G), 0))
    fitting.plots(d, out, r, curve, t, "Data and fitted curve")
    out.text("Fitted model", f"{d.yname} = {model}\n" + "\n".join(f"{n} = {v:.6g} +/- {e:.2g} {u}".rstrip() for n, v, e, u in zip(names, q, se, units)))


if __name__ == "__main__":
    main(run)
