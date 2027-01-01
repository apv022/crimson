import numpy as np
from scipy import optimize

import crimson_expr as ex
from crimson_out import axis, line, main


def residual_text(eq):
    left, right = ex.split_equation(eq)
    return left if right is None else f"({left}) - ({right})"


def run(p, out):
    consts = p["constants"]
    eqs = ex.lines_of(p["equations"])
    if not eqs:
        raise ex.ExprError("there are no equations")
    guess = p["guess"]
    for c in list(consts) + list(guess):
        ex.check_name(c)
    fns = [ex.Function(residual_text(e)) for e in eqs]
    names = sorted({n for f in fns for n in f.names} - set(consts))
    unknown = list(guess) if guess else names
    stray = set(names) - set(unknown)
    if stray:
        raise ex.ExprError(f"{sorted(stray)[0]!r} is neither a constant nor an unknown with a starting value")
    if len(unknown) != len(eqs):
        raise ex.ExprError(f"{len(eqs)} equation(s) but {len(unknown)} unknown(s): {', '.join(unknown) or 'none'}")
    if not guess and len(unknown) == 1:
        return interval(p, out, fns[0], unknown[0], consts, float(p["from"]), float(p["to"]))
    if not guess:
        raise ex.ExprError("give a starting value for each unknown (guess)")
    x0 = np.array([guess[u] for u in unknown], dtype=float)

    def f(x):
        env = dict(consts)
        env.update(zip(unknown, x))
        return np.array([float(fn(env)) for fn in fns])

    f0 = f(x0)
    if not np.isfinite(f0).all():
        raise ex.ExprError("the equations are not finite at the starting values")
    best = None
    for method in ("hybr", "lm"):
        s = optimize.root(f, x0, method=method, tol=1e-13)
        r = np.abs(f(s.x)).max()
        if np.isfinite(r) and (best is None or r < best[1]):
            best = (s.x, r, method, s.nfev)
    if best is None:
        raise ex.ExprError("no root found from these starting values")
    x, r, method, nfev = best
    # Differences on the scale of each unknown, which may be 1e-9 or 1e9.
    size = np.maximum(np.abs(x), np.abs(x0))
    size[size == 0] = 1.0
    J = np.empty((len(x), len(x)))
    for i in range(len(x)):
        h = np.zeros(len(x))
        h[i] = 1e-6 * size[i]
        J[:, i] = (f(x + h) - f(x - h)) / (2 * h[i])
    if not np.isfinite(J).all():
        raise ex.ExprError("no root found from these starting values (the equations are not finite around the best point)")
    if not at_root(J * size, f(x)):
        raise ex.ExprError(f"no root found from these starting values (the smallest residual reached was {r:.3g})")
    s = np.linalg.svd(J, compute_uv=False)
    for u, v in zip(unknown, x):
        out.metric(u, v, "", f"solution for {u}")
    out.metric("max_residual", r, "", "largest absolute residual of the equations at the solution")
    out.metric("jacobian_condition", s[0] / s[-1] if s[-1] > 0 else float("inf"), "", "condition number of the Jacobian at the solution")
    out.metric("evaluations", nfev, "", "evaluations of the equations")
    out.table("Solution", ["unknown", "starting value", "value"], [[u, a, b] for u, a, b in zip(unknown, x0, x)])
    out.table("Residuals", ["equation", "residual"], [[e, v] for e, v in zip(eqs, f(x))])
    # Judge a repeated root with every equation and unknown on its own scale.
    rows = np.abs(J * size).max(axis=1)
    even = np.linalg.svd(J * size / np.where(rows > 0, rows, 1)[:, None], compute_uv=False)
    if even[-1] < 1e-8 * even[0] or not rows.all():
        out.warn("the Jacobian is nearly singular at the solution: it may be a repeated root and less accurate")
    out.assume("This is the root reached from the starting values; other roots may exist.")


def at_root(J, r):
    """Whether a linear step shorter than a millionth of the unknowns would
    remove the residual r. The size of r alone says nothing: it depends on the
    units of the equations. J is per unit of each unknown's own size."""
    if not r.any():
        return True
    rows = np.abs(J).max(axis=1)
    if ((rows == 0) & (r != 0)).any():
        return False
    rows[rows == 0] = 1.0
    A, b = J / rows[:, None], r / rows
    step = np.linalg.lstsq(A, b, rcond=1e-12)[0]
    return np.linalg.norm(A @ step - b) <= 0.1 * np.linalg.norm(b) + 1e-12 and np.abs(step).max() <= 1e-6


def interval(p, out, fn, name, consts, a, b):
    if not b > a:
        raise ex.ExprError("to must be larger than from")

    def f(x):
        env = dict(consts)
        env[name] = x
        return fn(env)

    xs = np.linspace(a, b, 4001)
    ys = np.broadcast_to(np.asarray(f(xs), dtype=float), xs.shape)
    ok = np.isfinite(ys)
    if not ok.any():
        raise ex.ExprError("the function is not finite anywhere in the interval")
    scale = np.abs(ys[ok]).max() or 1.0
    roots, poles, jumps = [], [], []
    for i in range(len(xs) - 1):
        if not (ok[i] and ok[i + 1]):
            continue
        if ys[i] == 0:
            roots.append(xs[i])
        elif ys[i] * ys[i + 1] < 0:
            r = optimize.brentq(lambda x: float(f(np.float64(x))), xs[i], xs[i + 1], xtol=4e-16 * max(abs(xs[i]), abs(xs[i + 1]), 1e-300) + 1e-300, rtol=8.9e-16, maxiter=300)
            # A sign change through infinity is a pole and one through a step is
            # a jump; only a continuous one is a root.
            d = 1e-11 * (xs[i + 1] - xs[i])
            d = max(d, 4 * np.spacing(abs(r)))
            leap = abs(float(f(np.float64(r + d))) - float(f(np.float64(r - d))))
            if not abs(float(f(np.float64(r)))) <= max(abs(ys[i]), abs(ys[i + 1])):
                poles.append(r)
            elif leap > 1e-3 * abs(ys[i + 1] - ys[i]):
                jumps.append(r)
            else:
                roots.append(r)
    if ok[-1] and ys[-1] == 0:
        roots.append(xs[-1])
    # Touching roots have no sign change: look for small local minima of |f|.
    g = np.abs(ys)
    for i in range(1, len(xs) - 1):
        if ok[i - 1:i + 2].all() and g[i] <= g[i - 1] and g[i] <= g[i + 1] and ys[i - 1] * ys[i + 1] > 0 and g[i] < 1e-3 * scale and ys[i] != 0:
            s = optimize.minimize_scalar(lambda x: abs(float(f(np.float64(x)))), bounds=(xs[i - 1], xs[i + 1]), method="bounded", options={"xatol": 1e-12})
            if s.fun < 1e-10 * scale:
                roots.append(s.x)
    if len(roots) > 1000:
        raise ex.ExprError("more than 1000 roots in the interval; choose a shorter one")
    roots = sorted(roots)
    if not roots:
        raise ex.ExprError(f"no root of the equation was found between {a:g} and {b:g}")
    res = [abs(float(f(np.float64(r)))) for r in roots]
    out.metric("root_count", len(roots), "", "roots found in the interval")
    for i, r in enumerate(roots[:20]):
        out.metric(f"{name}_{i + 1}", r, "", f"root {i + 1}, ascending")
    out.metric("max_residual", max(res), "", "largest absolute residual at the roots")
    out.table("Roots", [name, "residual"], [[r, e] for r, e in zip(roots, res)])
    shown = np.where(np.abs(ys) > 50 * np.median(np.abs(ys[ok])) + 1e-300, np.nan, ys) if poles else ys
    out.plot("Left side minus right side", axis(name), axis("f"), [line("f", xs, shown), line("roots", roots, np.zeros(len(roots)), "points")])
    if jumps:
        out.warn(f"{len(jumps)} sign change(s) across a jump were ignored, the first at {jumps[0]:.6g}")
    if poles:
        out.warn(f"{len(poles)} sign change(s) through infinity were ignored")
    out.assume("The interval is searched on 4001 points: two roots closer than one step apart can be missed.")


if __name__ == "__main__":
    main(run)
