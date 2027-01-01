import json

import mpmath
import sympy as sp

import crimson_expr as ex
from crimson_out import axis, line, main

POINTS = (0.37, 1.31, 2.03, 0.71, 2.77)


def numeric(expr, subs):
    """Complex value of an expression at a point, or None."""
    try:
        v = complex(expr.evalf(20, subs=subs))
    except (TypeError, ValueError, ArithmeticError, AttributeError):
        return None
    return v if abs(v) < 1e200 else None


def samples(symbols, n=5):
    out = []
    for k in range(n):
        out.append({s: sp.Rational(str(round(POINTS[(k + 2 * i) % 5] + 0.013 * i, 6))) for i, s in enumerate(symbols)})
    return out


def difference(a, b, points):
    """Largest relative difference of two expressions over sample points."""
    worst, used = 0.0, 0
    for s in points:
        x, y = numeric(a, s), numeric(b, s)
        if x is None or y is None:
            continue
        used += 1
        worst = max(worst, abs(x - y) / max(abs(x), abs(y), 1e-12, 1.0 if abs(x) < 1e-9 else 0))
    return worst, used


def slope(f, var, point):
    """Numerical derivative of f, independent of SymPy's diff."""
    rest = {s: v for s, v in point.items() if s != var}
    g = f.subs(rest)
    try:
        return complex(mpmath.diff(lambda x: mpmath.mpmathify(g.evalf(mpmath.mp.dps + 10, subs={var: sp.Float(x, mpmath.mp.dps + 10)})), mpmath.mpf(point[var].p) / point[var].q))
    except (TypeError, ValueError, ArithmeticError):
        return None


def run(p, out):
    mpmath.mp.dps = 25
    task = p["task"]
    names = [ex.check_name(v.strip()) for v in str(p["variable"]).split(",") if v.strip()]
    if not names:
        raise ex.ExprError("name the variable")
    if task != "solve" and len(names) != 1:
        raise ex.ExprError("this task takes one variable")
    lines = ex.lines_of(p["expression"])
    if not lines:
        raise ex.ExprError("the expression is empty")
    if task != "solve" and len(lines) != 1:
        raise ex.ExprError("give one expression")
    flags = {"real": {"real": True}, "positive": {"positive": True}, "complex": {}}[p["assume"]]
    trees = []
    for ln in lines:
        left, right = ex.split_equation(ln)
        if right is not None and task != "solve":
            raise ex.ExprError("an equation can only be solved; leave out the = for this task")
        trees.append(ex.parse(left if right is None else f"({left}) - ({right})"))
    bounds = [str(p.get(k) or "").strip() for k in ("lower", "upper")]
    definite = task == "integrate" and any(bounds)
    if definite and not all(bounds):
        raise ex.ExprError("a definite integral needs both limits")
    btrees = [ex.parse(b, inf=True) for b in bounds] if definite else []
    every = sorted(set(names) | {n for t in trees for n in ex.free_names(t)} | {n for t in btrees for n in ex.free_names(t) if n != "inf"})
    sym = {n: sp.Symbol(n, **flags) for n in every}
    # A variable may be called e; it then hides the constant.
    fs = [ex.to_sympy(t, sym) for t in trees]
    f, var = fs[0], sym[names[0]]
    lim = [ex.to_sympy(t, sym) for t in btrees]
    free = [sym[n] for n in every]
    points = samples(free)
    err, used = 0.0, 0
    result = None
    if task == "differentiate":
        result = sp.simplify(sp.diff(f, var, p["order"]))
        if p["order"] == 1:
            for s in points:
                a, b = numeric(result, s), slope(f, var, s)
                if a is not None and b is not None:
                    used += 1
                    err = max(err, abs(a - b) / max(abs(a), abs(b), 1e-9))
        else:
            err, used = difference(result, sp.diff(sp.diff(f, var, p["order"] - 1), var), points)
    elif task == "integrate" and not definite:
        result = sp.integrate(f, var)
        if result.has(sp.Integral):
            raise ex.ExprError("SymPy found no closed form; use math.integrate for a number")
        result = sp.simplify(result)
        for s in points:
            a, b = numeric(f, s), slope(result, var, s)
            if a is not None and b is not None:
                used += 1
                err = max(err, abs(a - b) / max(abs(a), abs(b), 1e-9))
        out.assume("The constant of integration is left out.")
    elif task == "integrate":
        result = sp.integrate(f, (var, lim[0], lim[1]))
        if result.has(sp.Integral):
            raise ex.ExprError("SymPy found no closed form; use math.integrate for a number")
        if result in (sp.oo, -sp.oo, sp.zoo, sp.nan):
            raise ex.ExprError("the integral diverges")
        result = sp.simplify(result)
        for s in points[:3]:
            rest = {k: v for k, v in s.items() if k != var}
            g, a, b = f.subs(rest), lim[0].subs(rest), lim[1].subs(rest)
            try:
                q = complex(mpmath.quad(lambda x: mpmath.mpmathify(g.evalf(20, subs={var: sp.Float(x, 20)})), [mpmath.mpmathify(a.evalf(20)) if a.is_finite is not False else (mpmath.inf if a == sp.oo else -mpmath.inf),
                                                                                                                      mpmath.mpmathify(b.evalf(20)) if b.is_finite is not False else (mpmath.inf if b == sp.oo else -mpmath.inf)]))
            except (TypeError, ValueError, ArithmeticError):
                continue
            r = numeric(result, rest)
            if r is not None:
                used += 1
                err = max(err, abs(q - r) / max(abs(r), abs(q), 1e-9))
            if not rest:
                break
    elif task == "solve":
        targets = [sym[n] for n in names]
        found = sp.solve(fs, targets, dict=True)
        if not found:
            raise ex.ExprError("SymPy found no solution (there may be none, or none it can write down; math.roots finds numbers)")
        for s in found:
            for point in points[:3]:
                rest = {k: v for k, v in point.items() if k not in targets}
                full = {k: v for k, v in s.items()}
                for g in fs:
                    v = numeric(g.subs(full), rest)
                    size = max([abs(numeric(t.subs(full), rest) or 0) for t in sp.Add.make_args(sp.expand(g))] + [1e-12])
                    if v is not None:
                        used += 1
                        err = max(err, abs(v) / size)
        rows, count = [], 0
        for i, s in enumerate(found[:50]):
            for t in targets:
                if t not in s:
                    rows.append([i + 1, t.name, "any value", None, None])
                    continue
                v = numeric(s[t], {}) if not s[t].free_symbols else None
                rows.append([i + 1, t.name, sp.sstr(s[t]), None if v is None else v.real, None if v is None else v.imag])
                key = f"{t.name}_{i + 1}"
                if v is not None:
                    out.metric(key, v.real, "", f"{t.name} in solution {i + 1}" + (" (real part)" if abs(v.imag) > 1e-12 else ""))
                    if abs(v.imag) > 1e-12:
                        out.metric(key + "_imag", v.imag, "", f"imaginary part of {t.name} in solution {i + 1}")
                count += 1
        out.metric("solution_count", len(found), "", "solutions found")
        out.table("Solutions", ["solution", "unknown", "exact", "value", "imaginary part"], rows)
        text = "\n".join(", ".join(f"{k} = {sp.sstr(v)}" for k, v in s.items()) for s in found[:50])
        tex = r" \\ ".join(", ".join(f"{sp.latex(k)} = {sp.latex(v)}" for k, v in s.items()) for s in found[:50])
    else:
        result = {"simplify": sp.simplify, "expand": sp.expand, "factor": sp.factor}[task](f)
        err, used = difference(f, result, points)
    if result is not None:
        text, tex = sp.sstr(result), sp.latex(result)
        subs = {sym[k]: sp.Float(repr(v), 20) for k, v in p["values"].items() if k in sym}
        if set(p["values"]) - set(every):
            raise ex.ExprError(f"{sorted(set(p['values']) - set(every))[0]!r} does not appear in the expression")
        if result.free_symbols <= set(subs):
            v = numeric(result, subs)
            if v is not None:
                out.metric("value", v.real, "", "numerical value of the result" + (" (real part)" if abs(v.imag) > 1e-12 else ""))
                if abs(v.imag) > 1e-12:
                    out.metric("value_imag", v.imag, "", "imaginary part of the result")
        draw(p, out, f, result, var, text)
    if len(text) > 200_000:
        raise ex.ExprError("the result is too long to show")
    out.text_metric("result", text, "exact result")
    out.text("Result", text)
    out.text("LaTeX", tex)
    print(text[:2000])
    out.metric("check_points", used, "", "sample points at which the result was checked numerically")
    if used:
        out.metric("check_error", err, "", "largest relative difference in the numerical check")
        if err > 1e-6:
            out.warn(f"the numerical check differs by {err:.2g} (relative): do not trust the exact result. It may hold only for part of the range")
    else:
        out.warn("the result could not be checked numerically")
    if p["cross_check"]:
        maxima(p, trees, btrees, names, every, sym, result, found if task == "solve" else None, points)


def draw(p, out, f, result, var, text):
    """Plot the input and result when only the variable is left."""
    if result.free_symbols - {var} or f.free_symbols - {var} or not result.free_symbols:
        return
    import numpy as np
    try:
        g = ex.Function(text, {var.name})
    except ex.ExprError:
        return  # uses a function Crimson does not draw
    h = ex.Function(p["expression"].strip(), {var.name})
    x = np.linspace(0.01 if p["assume"] == "positive" else -5, 5, 1001)
    series = []
    for name, fn in (("input", h), ("result", g)):
        y = np.broadcast_to(np.asarray(fn({var.name: x}), dtype=float), x.shape)
        big = 50 * np.nanmedian(np.abs(np.where(np.isfinite(y), y, np.nan))) + 1e-9 if np.isfinite(y).any() else 1
        series.append(line(name, x, np.where(np.abs(y) > big, np.nan, y)))
    out.plot("Input and result", axis(var.name), axis("value"), series)


def maxima(p, trees, btrees, names, every, sym, result, found, points):
    """Write a Maxima job that solves the same problem independently, and what
    SymPy got, for the comparison step. Variables are renamed v0, v1, ..."""
    task = p["task"]
    m = {n: f"v{i}" for i, n in enumerate(every)}
    f = ex.to_maxima(trees[0], m)
    v = m[names[0]]
    job = ["display2d:false$", "fpprintprec:16$", "ratprint:false$"]
    if p["assume"] == "positive":
        job.append("assume(" + ",".join(f"{x}>0" for x in m.values()) + ")$")
    elif p["assume"] == "complex":
        job += [f"declare({x},complex)$" for x in m.values()]
    expect = []

    def ask(expr, value):
        expect.append([value.real, value.imag])
        job.append(f'print("@@v",{len(expect) - 1},float(realpart(rectform({expr}))),float(imagpart(rectform({expr}))))$')

    def at(expr, point):
        subs = ",".join(f"{m[k.name]}={ex.to_maxima(ex.parse(repr(float(x))), {})}" for k, x in point.items())
        return f"subst([{subs}],{expr})" if subs else expr

    if task == "solve":
        if len(names) != 1 or len(trees) != 1:
            raise ex.ExprError("the Maxima cross-check covers one equation in one unknown")
        if set(every) != set(names):
            raise ex.ExprError("the Maxima cross-check of a solution needs numeric coefficients")
        job.append(f"r:solve({f}=0,{v})$")
        job.append('print("@@n",length(r))$')
        job.append('for q in r do print("@@s",float(realpart(rectform(rhs(q)))),float(imagpart(rectform(rhs(q)))))$')
        sols = [numeric(s[sym[names[0]]], {}) for s in found]
        info = {"solutions": [[s.real, s.imag] for s in sols if s is not None]}
    else:
        call = {
            "differentiate": f"diff({f},{v},{p['order']})",
            "integrate": f"integrate({f},{v}" + (f",{',' .join(maxima_limit(t, m) for t in btrees)})" if btrees else ")"),
            "simplify": f"ratsimp({f})", "expand": f"expand({f})", "factor": f"factor({f})",
        }[task]
        job.append(f"r:{call}$")
        for a, b in zip(points[:-1], points[1:]):
            x, y = numeric(result, a), numeric(result, b)
            if x is None or y is None:
                continue
            if task == "integrate" and not btrees:
                # Antiderivatives may differ by a constant: compare differences in the variable only.
                b = dict(a, **{}) | {sym[names[0]]: b[sym[names[0]]]}
                y = numeric(result, b)
                if y is None:
                    continue
                ask(f"({at('r', b)})-({at('r', a)})", y - x)
            else:
                ask(at("r", a), x)
        info = {"values": expect}
    job.append('print("@@end")$')
    with open("crosscheck.mac", "w", encoding="ascii") as fh:
        fh.write("\n".join(job) + "\n")
    with open(".crimson/crosscheck.json", "w", encoding="ascii") as fh:
        json.dump(info, fh)


def maxima_limit(tree, m):
    s = ex.to_maxima(tree, m)
    return {"inf": "inf", "(-inf)": "minf"}.get(s, s)


if __name__ == "__main__":
    main(run)
