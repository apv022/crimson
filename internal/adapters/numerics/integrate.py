import re

import numpy as np
from scipy import integrate

import crimson_expr as ex
from crimson_out import axis, line, main


def run(p, out):
    consts = p["constants"]
    for c in consts:
        ex.check_name(c)
    limits = []
    for ln in ex.lines_of(p["limits"]):
        m = re.fullmatch(r"\s*(\w+)\s*(?:=|from)\s*(.+?)\s*(?:\.\.|\bto\b)\s*(.+?)\s*", ln)
        if not m:
            raise ex.ExprError(f"{ln!r}: write limits as x = 0 .. 1")
        name = ex.check_name(m.group(1))
        known = set(consts) | {v[0] for v in limits}
        if name in known:
            raise ex.ExprError(f"{name!r} is used twice")
        limits.append((name, ex.Function(m.group(2), known, inf=True), ex.Function(m.group(3), known, inf=True)))
    if not 1 <= len(limits) <= 3:
        raise ex.ExprError("give limits for one, two or three variables, one per line")
    fn = ex.Function(p["integrand"], set(consts) | {v[0] for v in limits})
    calls = [0]
    notes = []
    tol = {"epsabs": p["atol"], "epsrel": p["rtol"], "limit": 200}

    def level(i, env):
        name, lo, hi = limits[i]
        a, b = float(lo(env)), float(hi(env))
        if np.isnan(a) or np.isnan(b):
            raise ex.ExprError(f"a limit of {name} is not a number")
        worst = [0.0]

        def f(x):
            env[name] = np.float64(x)
            if i + 1 < len(limits):
                v, e = level(i + 1, env)
                worst[0] = max(worst[0], e)
                return v
            calls[0] += 1
            if calls[0] > 20_000_000:
                raise ex.ExprError("gave up after 20 million evaluations; loosen the tolerance")
            return float(fn(env))
        r = integrate.quad(f, a, b, full_output=1, **tol)
        env.pop(name, None)
        if len(r) > 3:
            notes.append(str(r[3]).split("\n")[0].strip())
        span = abs(b - a) if np.isfinite(b - a) else 1.0
        return r[0], r[1] + worst[0] * span

    value, err = level(0, dict(consts))
    if not np.isfinite(value):
        raise ex.ExprError("the integral is not finite; it may diverge")
    sc = p.get("scale")
    unit = sc["unit"] if sc else ""
    k = sc["factor"] if sc else 1.0
    out.metric("value", value / k, unit, "value of the integral")
    out.metric("error_estimate", err / k, unit, "estimated absolute error")
    out.metric("evaluations", calls[0], "", "integrand evaluations")
    for n in dict.fromkeys(notes):
        out.warn("QUADPACK: " + n)
    if err > max(1e-6 * abs(value), 10 * p["atol"]):
        out.warn(f"the estimated error ({err:.2g}) is large; the integral may diverge or need splitting")
    if len(limits) == 1:
        name, lo, hi = limits[0]
        a, b = float(lo(consts)), float(hi(consts))
        if np.isinf(a) and np.isinf(b):
            a, b = -10.0, 10.0
        elif np.isinf(b):
            b = a + max(10.0, abs(a))
        elif np.isinf(a):
            a = b - max(10.0, abs(b))
        x = np.linspace(a, b, 1001)
        env = dict(consts)
        env[name] = x
        y = np.broadcast_to(np.asarray(fn(env), dtype=float), x.shape)
        out.plot("Integrand", axis(name), axis("f"), [line(p["integrand"][:60], x, y)])


if __name__ == "__main__":
    main(run)
