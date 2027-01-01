import re

import numpy as np
from scipy.integrate import solve_ivp

import crimson_expr as ex
from crimson_out import axis, line, main, write_csv

PRIME = re.compile(r"([A-Za-z_]\w*)('+)")
SUFFIX = {1: "_dot", 2: "_ddot", 3: "_dddot", 4: "_ddddot"}
MAX_CALLS = 5_000_000


def plain(text):
    """x' becomes x_dot, x'' becomes x_ddot, dx/dt becomes x_dot."""
    text = re.sub(r"\bd([A-Za-z_]\w*)\s*/\s*dt\b", r"\1'", text)

    def sub(m):
        n = len(m.group(2))
        if n > 4:
            raise ex.ExprError("derivatives up to the fourth order are supported")
        return m.group(1) + SUFFIX[n]
    return PRIME.sub(sub, text)


def order_of(left):
    left = re.sub(r"^d([A-Za-z_]\w*)\s*/\s*dt$", r"\1'", left.strip())
    m = PRIME.fullmatch(left)
    if not m:
        raise ex.ExprError(f"{left!r}: write each equation as x' = ... or x'' = ...")
    if len(m.group(2)) > 4:
        raise ex.ExprError("derivatives up to the fourth order are supported")
    return ex.check_name(m.group(1)), len(m.group(2))


def run(p, out):
    consts = p["constants"]
    states, rhs, label = [], {}, {}
    for eq in ex.lines_of(p["equations"]):
        left, right = ex.split_equation(eq)
        if right is None:
            raise ex.ExprError(f"{eq!r} has no = sign")
        base, order = order_of(left)
        chain = [base] + [base + SUFFIX[k] for k in range(1, order)]
        for k, s in enumerate(chain):
            if s in states:
                raise ex.ExprError(f"{base} has two equations")
            states.append(s)
            label[s] = base + "'" * k
            rhs[s] = chain[k + 1] if k + 1 < order else right
    if not states:
        raise ex.ExprError("there are no equations")
    if len(states) > 200:
        raise ex.ExprError("at most 200 states are supported")
    clash = (set(states) | {"t"}) & set(consts)
    if clash:
        raise ex.ExprError(f"{sorted(clash)[0]!r} is both a constant and a variable")
    for c in consts:
        ex.check_name(c)
    known = set(states) | {"t"} | set(consts)
    fns = [ex.Function(plain(rhs[s]), known) for s in states]
    given = {plain(k): v for k, v in p["initial"].items()}
    extra = set(given) - set(states)
    if extra:
        raise ex.ExprError(f"initial value for {sorted(extra)[0]!r}, which is not a state (states: {', '.join(label.values())})")
    missing = [label[s] for s in states if s not in given]
    if missing:
        out.warn("no initial value was given for " + ", ".join(missing) + "; 0 was used")
    y0 = np.array([given.get(s, 0.0) for s in states])
    t0, t1 = p["start"], p["end"]
    if not t1 > t0:
        raise ex.ExprError("the end time must be after the start time")
    calls = [0]

    def f(t, y):
        calls[0] += 1
        if calls[0] > MAX_CALLS:
            raise ex.ExprError(f"gave up after {MAX_CALLS} evaluations at t = {t:g}; the problem may be stiff (try Radau or BDF)")
        env = dict(zip(states, y))
        env.update(consts)
        env["t"] = t
        return [fn(env) for fn in fns]

    if not np.isfinite(f(t0, y0)).all():
        raise ex.ExprError("the right-hand side is not finite at the initial values")
    events = None
    if str(p.get("stop") or "").strip():
        g = ex.Function(plain(p["stop"]), known)

        def reached(t, y):
            env = dict(zip(states, y))
            env.update(consts)
            env["t"] = t
            # Zero at the start is where the motion begins, not where it ends.
            return float(g(env)) if t > t0 else away
        # The sign just after the start, seen along the first tiny step.
        away = reached(np.nextafter(t0, t1), y0)
        if away == 0:
            h = 1e-9 * (t1 - t0)
            away = reached(t0 + h, y0 + h * np.array(f(t0, y0), dtype=float))
        if away == 0:
            h = 1e-6 * (t1 - t0)
            away = reached(t0 + h, y0 + h * np.array(f(t0 + h, y0 + h * np.array(f(t0, y0), dtype=float)), dtype=float))
        reached.terminal = True
        events = reached
    grid = np.linspace(t0, t1, p["points"])
    # Without a limit the solver takes huge steps through a quiet stretch and
    # never sees a short pulse in it.
    longest = (t1 - t0) / 1000

    def solve(rtol, atol):
        s = solve_ivp(f, (t0, t1), y0, method=p["method"], rtol=rtol, atol=atol, t_eval=grid, events=events, max_step=longest)
        if s.status < 0 or not np.isfinite(s.y).all():
            where = s.t[-1] if len(s.t) else t0
            raise ex.ExprError(f"the solver stopped near t = {where:g}: {s.message} The solution may blow up there, or the problem is stiff (try Radau).")
        return s

    sol = solve(p["rtol"], p["atol"])
    nfev = sol.nfev
    print(f"{p['method']}: {len(sol.t)} output points, {nfev} evaluations")
    print("@@progress 0.6 checking the tolerance")
    fine = solve(max(p["rtol"] * 1e-2, 3e-14), p["atol"] * 1e-2)
    n = min(len(sol.t), len(fine.t))
    scale = np.abs(fine.y).max(axis=1)
    scale = np.where(scale == 0, 1, scale)
    err = (np.abs(sol.y[:, :n] - fine.y[:, :n]) / scale[:, None]).max()
    t, y = sol.t, sol.y
    if events is not None and sol.status == 1:
        te = sol.t_events[0][0]
        out.metric("stop_time", te, "s", "time at which the stop expression reached zero")
        t, y = np.append(t, te), np.column_stack([y, sol.y_events[0][0]])
    elif events is not None:
        out.warn("the stop expression did not reach zero before the end time")
    env = dict(zip(states, y))
    env.update(consts)
    env["t"] = t
    curves = [(s, label[s], y[i]) for i, s in enumerate(states)]
    for ln in ex.lines_of(p.get("outputs")):
        name, right = ex.split_equation(ln)
        if right is None:
            raise ex.ExprError(f"output {ln!r}: write name = expression")
        ex.check_name(name)
        if name in env:
            raise ex.ExprError(f"output {name!r} is already a variable")
        v = np.broadcast_to(np.asarray(ex.Function(plain(right), set(env))(env), dtype=float), t.shape)
        env[name] = v
        curves.append((name, name, v))
    scales = {plain(k): v for k, v in p["units"].items()}
    bad = set(scales) - {c[0] for c in curves}
    if bad:
        raise ex.ExprError(f"a unit is given for {sorted(bad)[0]!r}, which is not a state or output")
    groups, columns, heads = {}, [t], ["t [s]"]
    for key, name, v in curves:
        sc = scales.get(key)
        unit = sc["unit"] if sc else ""
        if sc:
            v = (v - sc["offset"]) / sc["factor"]
        out.metric(f"{key}_end", v[-1], unit, f"{name} at the end")
        out.metric(f"{key}_max", v.max(), unit, f"largest {name} at the output points")
        out.metric(f"{key}_min", v.min(), unit, f"smallest {name} at the output points")
        groups.setdefault(unit, []).append((name, v))
        columns.append(v)
        heads.append(f"{name} [{unit}]" if unit else name)
    for unit, items in groups.items():
        names = ", ".join(n for n, _ in items[:4])
        out.plot(f"{names} over time", axis("t", "s"), axis(names if len(items) < 3 else "value", unit), [line(n, t, v) for n, v in items[:20]])
    if len(states) >= 2:
        a, b = curves[0], curves[1]
        ua, ub = scales.get(a[0], {}).get("unit", ""), scales.get(b[0], {}).get("unit", "")
        out.plot(f"Phase plane: {b[1]} against {a[1]}", axis(a[1], ua), axis(b[1], ub), [line("trajectory", columns[1], columns[2])])
    out.metric("evaluations", nfev, "", "right-hand side evaluations")
    out.metric("tolerance_change", err, "", "largest relative change of any state when the tolerances are tightened 100 times")
    out.assume(f"Changes shorter than {longest:g} s (a thousandth of the time span) can be missed; simulate a shorter span to resolve them.")
    out.assume("Constants and initial values are converted to SI; the equations must be consistent in SI units.")
    if err > 1e-2:
        out.warn(f"the solution changed by {err:.2g} (relative) with tighter tolerances: do not trust it (the system may be chaotic or the tolerance too loose)")
    write_csv("solution.csv", heads, columns)


if __name__ == "__main__":
    main(run)
