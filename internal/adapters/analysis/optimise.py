import numpy as np
from scipy import optimize

import crimson_expr as ex
from crimson_out import axis, line, main


def run(p, out):
    consts = p["constants"]
    vs = p["variables"]
    if not vs:
        raise ex.ExprError("name at least one variable with its range")
    names = [ex.check_name(v["name"]) for v in vs]
    if len(set(names)) != len(names):
        raise ex.ExprError("two variables have the same name")
    clash = set(names) & set(consts)
    if clash:
        raise ex.ExprError(f"{sorted(clash)[0]!r} is both a constant and a variable")
    lo, hi = np.array([v["min"] for v in vs]), np.array([v["max"] for v in vs])
    for n, a, b in zip(names, lo, hi):
        if not a < b:
            raise ex.ExprError(f"{n}: the minimum must be below the maximum")
    if len(names) > 30:
        raise ex.ExprError("at most 30 variables are supported")
    known = set(names) | set(consts)
    obj = ex.Function(p["objective"], known)
    sign = -1.0 if p["goal"] == "maximise" else 1.0
    calls = [0]

    def env(x):
        e = dict(consts)
        e.update(zip(names, lo + (hi - lo) * np.asarray(x)))
        return e
    cons = []  # (text, fn that must be >= 0, equality)
    for ln in ex.lines_of(p.get("constraints")):
        op = next((o for o in ("<=", ">=", "=", "<", ">") if o in ln), None)
        if op is None:
            raise ex.ExprError(f"{ln!r}: write a constraint as left <= right, left >= right or left = right")
        a, b = ln.split(op, 1)
        fa, fb = ex.Function(a, known), ex.Function(b, known)
        s = 1.0 if op in (">=", ">", "=") else -1.0
        cons.append((ln, lambda x, fa=fa, fb=fb, s=s: s * (float(fa(env(x))) - float(fb(env(x)))), op == "=", fa, fb, s))

    def violation(x):
        worst = 0.0
        for _, g, eq, fa, fb, _ in cons:
            v = g(x)
            size = max(1e-12, abs(float(fa(env(x)))), abs(float(fb(env(x)))))
            worst = max(worst, (abs(v) if eq else max(0.0, -v)) / size)
        return worst if np.isfinite(worst) else np.inf

    def f(x):
        calls[0] += 1
        if calls[0] > 2_000_000:
            raise ex.ExprError("gave up after two million evaluations")
        v = float(obj(env(x)))
        return sign * v if np.isfinite(v) else 1e300
    # A global search inside the box, then a gradient method from the best points.
    rng = np.random.default_rng(p["seed"])
    dim = len(names)
    from scipy.stats import qmc
    pts = qmc.Sobol(dim, seed=rng).random(max(64, 2 ** int(np.ceil(np.log2(32 * dim)))))
    pts = np.vstack([np.full(dim, 0.5), pts])
    vals = np.array([f(x) for x in pts])
    ok = vals < 1e299
    if not ok.any():
        raise ex.ExprError("the objective is not finite anywhere it was tried")
    size = max(np.ptp(vals[ok]), 1e-300)
    merit = vals + size * 10 * np.array([min(violation(x), 1e6) for x in pts])
    starts = [pts[i] for i in np.argsort(merit)[:p["starts"]]]
    if not cons:
        de = optimize.differential_evolution(f, [(0, 1)] * dim, seed=rng, maxiter=200, popsize=12, tol=1e-10, polish=False)
        starts.insert(0, de.x)
    print("@@progress 0.5 refining")
    slsqp = [{"type": "eq" if c[2] else "ineq", "fun": c[1]} for c in cons]
    results = []
    for x0 in starts:
        try:
            r = optimize.minimize(lambda x: f(np.clip(x, 0, 1)) / size, x0, method="SLSQP", bounds=[(0, 1)] * dim, constraints=slsqp, options={"maxiter": 500, "ftol": 1e-15})
        except (ValueError, np.linalg.LinAlgError):
            continue
        for x in (np.clip(r.x, 0, 1), x0):
            v = f(x)
            if v < 1e299 and violation(x) <= 1e-6:
                results.append((v, tuple(x)))
    if not results:
        raise ex.ExprError("no point satisfies all constraints" if cons else "no finite minimum was found")
    results.sort(key=lambda r: r[0])
    x = np.array(results[0][1])
    if not cons:  # squeeze out what the gradient differences left
        r = optimize.minimize(f, x, method="Nelder-Mead", bounds=[(0, 1)] * dim, options={"xatol": 1e-10, "fatol": 1e-15 * size, "maxiter": 400 * dim, "initial_simplex": np.clip(np.vstack([x, x + 1e-4 * np.eye(dim)]), 0, 1)})
        if r.fun < results[0][0]:
            x = r.x
    best = float(obj(env(x)))
    real = lo + (hi - lo) * x
    scales = p["units"]

    def show(name, v):
        s = scales.get(name)
        return ((v - s["offset"]) / s["factor"], s["unit"]) if s else (v, "")
    v, u = show("objective", best)
    out.metric("objective", v, u, "best value of the objective")
    rows = []
    for n, val, a, b, q in zip(names, real, lo, hi, x):
        v, u = show(n, val)
        out.metric(n, v, u, f"{n} at the optimum")
        at = "minimum" if q < 1e-7 else "maximum" if q > 1 - 1e-7 else ""
        rows.append([n, v, u, show(n, a)[0], show(n, b)[0], at])
        if at:
            out.warn(f"{n} ended at its {at}; the best value may lie outside the range")
    out.table("Optimum", ["variable", "value", "unit", "from", "to", "at bound"], rows)
    if cons:
        out.metric("max_violation", violation(x), "", "largest relative violation of a constraint")
        out.table("Constraints", ["constraint", "left", "right", "active"], [[c[0], float(c[3](env(x))), float(c[4](env(x))), "yes" if abs(c[1](x)) <= 1e-6 * max(1e-12, abs(float(c[4](env(x)))), abs(float(c[3](env(x))))) else "no"] for c in cons])
    near = sum(1 for r in results if abs(r[0] - results[0][0]) <= 1e-6 * max(size, 1e-300))
    out.metric("agreeing_starts", near, "", "local searches that ended at the same objective")
    out.metric("evaluations", calls[0], "", "objective evaluations")
    out.assume("The search is global in practice but not proven: another optimum outside the range or in a very narrow valley can be missed.")
    draw(out, p, names, vs, lo, hi, real, obj, consts, cons, show, best)


def draw(out, p, names, vs, lo, hi, best_x, obj, consts, cons, show, best):
    if len(names) == 1:
        n = names[0]
        g = np.linspace(lo[0], hi[0], 1001)
        y = np.broadcast_to(np.asarray(obj({**consts, n: g}), dtype=float), g.shape)
        xu, yu = show(n, 0)[1], show("objective", 0)[1]
        out.plot("Objective", axis(n, xu), axis("objective", yu), [line("objective", show(n, g)[0], show("objective", y)[0]), line("optimum", [show(n, best_x[0])[0]], [show("objective", best)[0]], "points")])
        return
    # A slice through the optimum along the first two variables.
    a, b = names[:2]
    gx, gy = np.linspace(lo[0], hi[0], 121), np.linspace(lo[1], hi[1], 121)
    X, Y = np.meshgrid(gx, gy)
    e = {**consts, **{n: v for n, v in zip(names, best_x)}, a: X, b: Y}
    Z = np.broadcast_to(np.asarray(obj(e), dtype=float), X.shape)
    ok = np.ones(X.shape, dtype=bool)
    for _, _, eq, fa, fb, s in cons:
        if not eq:
            ok &= np.broadcast_to(s * (np.asarray(fa(e), dtype=float) - np.asarray(fb(e), dtype=float)) >= 0, X.shape)
    sx, sy = show(a, gx)[0], show(b, gy)[0]
    out.field(f"Objective over {a} and {b}" + (" (blank where a constraint is broken)" if any(not c[2] for c in cons) else ""), np.where(ok, show("objective", Z)[0], np.nan),
              float(sx[0]), float(sy[0]), float(sx[1] - sx[0]), float(sy[1] - sy[0]), "objective", show("objective", 0)[1], show(a, 0)[1])
    for i, n in enumerate(names[:6]):
        g = np.linspace(lo[i], hi[i], 401)
        y = np.broadcast_to(np.asarray(obj({**consts, **dict(zip(names, best_x)), n: g}), dtype=float), g.shape)
        out.plot(f"Objective along {n} through the optimum", axis(n, show(n, 0)[1]), axis("objective", show("objective", 0)[1]), [line("objective", show(n, g)[0], show("objective", y)[0]), line("optimum", [show(n, best_x[i])[0]], [show("objective", best)[0]], "points")])


if __name__ == "__main__":
    main(run)
