import numpy as np

import crimson_expr as ex
import lti
from crimson_out import axis, line, main, write_csv


def build(p):
    c, dt = p["constants"], p["sample_time"]
    delay = p["delay"]
    if dt and delay and abs(delay / dt - round(delay / dt)) > 1e-6:
        raise ex.ExprError("the delay of a sampled system must be a whole number of samples")
    if str(p.get("a") or "").strip():
        A = ex.matrix(p["a"], c, "A")
        n = len(A)
        if A.shape[1] != n:
            raise ex.ExprError("A must be square")
        if n > 100:
            raise ex.ExprError("systems up to order 100 are supported")
        B, C = ex.matrix(p.get("b") or "", c, "B"), ex.matrix(p.get("c") or "", c, "C")
        if B.shape[0] != n and B.shape == (1, n):
            B = B.T
        if B.shape[0] != n or C.shape[1] != n:
            raise ex.ExprError(f"B needs {n} rows and C needs {n} columns (B is {B.shape[0]} by {B.shape[1]}, C is {C.shape[0]} by {C.shape[1]})")
        D = ex.matrix(p["d"], c, "D") if str(p.get("d") or "").strip() else np.zeros((C.shape[0], B.shape[1]))
        if D.shape != (C.shape[0], B.shape[1]):
            raise ex.ExprError(f"D must be {C.shape[0]} by {B.shape[1]}")
        i, o = p["input"] - 1, p["output"] - 1
        if i >= B.shape[1] or o >= C.shape[0]:
            raise ex.ExprError(f"the system has {B.shape[1]} input(s) and {C.shape[0]} output(s)")
        s = lti.LTI(ss=(A, B[:, [i]], C[[o]], D[[o]][:, [i]]), dt=dt, delay=delay)
        s.keep_ss = True
        return s, (A, B, C)
    n, d = lti.rational(p["system"], "z" if dt else "s", c)
    return lti.LTI(n, d, dt=dt, delay=delay), None


def run(p, out):
    sys, full = build(p)
    analyse(sys, p, out, full)


def analyse(sys, p, out, full=None):
    out.metric("order", len(sys.poles), "", "number of poles")
    stable = sys.stable()
    out.metric("stable", int(stable), "", "1 when every pole is " + ("inside the unit circle" if sys.dt else "in the left half plane"))
    dc = sys.dc()
    out.metric("dc_gain", dc, "", "gain at zero frequency (null for an integrator)")
    if full is not None:
        A, B, C = full
        n = len(A)
        if n <= 30:
            K, O = [B], [C]
            for _ in range(n - 1):
                K.append(A @ K[-1])
                O.append(O[-1] @ A)
            out.metric("controllable_rank", int(np.linalg.matrix_rank(np.hstack(K))), "", f"rank of the controllability matrix (full is {n})")
            out.metric("observable_rank", int(np.linalg.matrix_rank(np.vstack(O))), "", f"rank of the observability matrix (full is {n})")
    rows = []
    order = np.lexsort((sys.poles.imag, sys.poles.real))
    for q in sys.poles[order]:
        s = np.log(q) / sys.dt if sys.dt and abs(q) > 1e-12 else q
        wn = abs(s)
        rows.append(["pole", q.real, q.imag, wn / (2 * np.pi), -s.real / wn if wn > 0 else None, -1 / s.real if s.real < 0 else None])
    for q in sys.zeros:
        rows.append(["zero", q.real, q.imag, None, None, None])
    out.table("Poles and zeros", ["kind", "real", "imaginary", ("natural frequency", "Hz"), "damping ratio", ("time constant", "s")], rows)
    if len(sys.poles):
        s = np.log(sys.poles + 0j) / sys.dt if sys.dt else sys.poles
        with np.errstate(all="ignore"):
            z = np.where(np.abs(s) > 1e-12, -s.real / np.abs(s), 1.0)
        k = int(np.argmin(z))
        out.metric("min_damping", z[k], "", "smallest damping ratio of any pole")
        out.metric("min_damping_frequency", abs(s[k]) / (2 * np.pi), "Hz", "natural frequency of that pole")
    for q in sys.poles:
        if len(sys.zeros) and np.abs(sys.zeros - q).min() < 1e-6 * max(1, abs(q)):
            out.warn(f"a pole and a zero nearly cancel at {q:.4g}: that mode is hidden from this input or output")
            break
    pz = [line("poles", sys.poles.real, sys.poles.imag, "points")] if len(sys.poles) else []
    if len(sys.zeros):
        pz.append(line("zeros", sys.zeros.real, sys.zeros.imag, "points"))
    if sys.dt:
        a = np.linspace(0, 2 * np.pi, 181)
        pz.append(line("unit circle", np.cos(a), np.sin(a), "dashed"))
    if pz:
        unit = "" if sys.dt else "1/s"
        out.plot("Pole-zero map", axis("real part", unit), axis("imaginary part", unit), pz, equal=True)

    bode(sys, p, out)
    loop = margins(sys, out)
    if p.get("closed_loop"):
        if loop is None:
            raise ex.ExprError("the loop cannot be closed")
        sys, stable = loop, loop.stable()
        out.assume("The step and impulse responses are of the closed loop L/(1+L)" + (", with the dead time replaced by an 8th order Pade approximation." if p["delay"] and not sys.dt else "."))
    responses(sys, p, out, stable)


def bode(sys, p, out):
    lo, hi = p.get("from"), p.get("to")
    w = sys.grid(2 * np.pi * lo if lo else None, 2 * np.pi * hi if hi else None, 1500)
    h = sys.jw(w)
    keep = np.isfinite(h) & (np.abs(h) > 0)
    w, h = w[keep], h[keep]
    if not len(w):
        return
    f, mag, ph = w / (2 * np.pi), 20 * np.log10(np.abs(h)), lti.phase_deg(sys, w, h)
    out.plot("Bode diagram", axis("frequency", "Hz", log=True), axis("gain", "dB"), [line("gain", f, mag), line("phase", f, ph, axis="y2", unit="deg")], y2=axis("phase", "deg"))
    write_csv("bode.csv", ["frequency [Hz]", "gain [dB]", "phase [deg]"], [f, mag, ph])
    k = int(np.argmax(mag))
    dc = sys.dc()
    if np.isfinite(dc) and dc != 0:
        if 0 < k < len(w) - 1 and mag[k] > 20 * np.log10(abs(dc)) + 0.01:
            from scipy.optimize import minimize_scalar
            r = minimize_scalar(lambda x: -abs(sys.jw(x)[0]), bounds=(w[k - 1], w[k + 1]), method="bounded", options={"xatol": 1e-10 * w[k]})
            out.metric("resonance_frequency", r.x / (2 * np.pi), "Hz", "frequency of the largest gain")
            out.metric("resonance_peak_db", 20 * np.log10(-r.fun / abs(dc)), "", "largest gain in dB over the zero-frequency gain")
        level = abs(dc) / np.sqrt(2)
        full = sys.grid()
        down = [x for x in lti.crossings(lambda v: np.log(np.abs(sys.jw(v)) / level), full)]
        if down and abs(sys.jw(full[0])[0]) > level:
            out.metric("bandwidth", down[0] / (2 * np.pi), "Hz", "first frequency where the gain is 3 dB below its zero-frequency value")


def margins(sys, out):
    """Margins of the system taken as a loop gain with unity negative feedback."""
    gains, phases, _ = lti.margins(sys)
    rows = []
    if gains:
        w, g = min(gains, key=lambda x: abs(np.log(x[1])))
        out.metric("gain_margin_db", 20 * np.log10(g), "", "gain margin in dB as a loop with unity negative feedback (the one closest to 0)")
        out.metric("phase_crossover", w / (2 * np.pi), "Hz", "frequency of that gain margin")
        rows += [["gain margin", x / (2 * np.pi), 20 * np.log10(v), "dB"] for x, v in gains[:50]]
    if phases:
        w, m = min(phases, key=lambda x: abs(x[1]))
        out.metric("phase_margin", m, "deg", "phase margin as a loop with unity negative feedback (the smallest)")
        out.metric("gain_crossover", w / (2 * np.pi), "Hz", "frequency of that phase margin")
        # Not always at the smallest phase margin: a fast crossover uses up its phase sooner.
        out.metric("delay_margin", min(np.radians(v % 360) / x for x, v in phases), "s", "extra dead time that would make the loop unstable")
        rows += [["phase margin", x / (2 * np.pi), v, "deg"] for x, v in phases[:50]]
    if rows:
        out.table("Stability margins (unity negative feedback)", ["margin", ("frequency", "Hz"), "value", "unit"], rows)
    try:
        T = lti.feedback(sys)
    except ex.ExprError:
        return None
    out.metric("closed_loop_stable", int(T.stable()), "", "1 when unity negative feedback around the system is stable")
    return T


def responses(sys, p, out, stable):
    t = lti.time_grid(sys, p.get("duration") or lti.horizon(sys))
    s, i = lti.step_and_impulse(sys, t)
    big = np.abs(s) < 1e30
    style = "points" if sys.dt and len(t) <= 200 else ""
    out.plot("Step response", axis("time", "s"), axis("output"), [line("step", t[big], s[big], style)])
    if not sys.dt and np.any(sys.ss[3]):
        out.warn("the output follows the input directly, so the impulse response also has an impulse at time 0 that the plot leaves out")
    ok = np.abs(i) < 1e30
    out.plot("Impulse response", axis("time", "s"), axis("output", "" if sys.dt else "1/s"), [line("impulse", t[ok], i[ok], style)])
    write_csv("responses.csv", ["time [s]", "step", "impulse [1/s]" if not sys.dt else "impulse"], [t, s, i])
    dc = sys.dc()
    if not stable:
        out.warn("the system shown in the step response is not stable")
        return
    if np.isfinite(dc) and abs(dc) > 1e-12:
        for k, v in lti.step_metrics(t, s, dc).items():
            unit = {"rise_time": "s", "settling_time": "s", "peak_time": "s", "overshoot": "%"}.get(k, "")
            text = {"rise_time": "10 % to 90 % rise time of the step response", "settling_time": "time after which the step response stays within 2 %",
                    "overshoot": "overshoot of the step response over its final value", "peak": "largest value of the step response", "peak_time": "time of that peak"}[k]
            out.metric(k, v, unit, text)


if __name__ == "__main__":
    main(run)
