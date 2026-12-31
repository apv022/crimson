import numpy as np

import crimson_expr as ex
import lti
from crimson_out import axis, line, main, write_csv


def march(p, ss, T, dt, m, delay, r, limits, record=1):
    """Time-march a sampled PID (period m*dt) and the exactly discretised
    plant. Returns time, output and actuator signal at every plant step."""
    A, B, C, _ = ss
    n = len(A)
    Ad, Bd = lti.discretise(A, B, dt)
    Bd = Bd[:, 0]
    c = C[0].copy()
    steps = int(round(T / dt))
    lag = int(round(delay / dt))
    buf = np.zeros(max(lag, 1))
    kp, ki, kd, tf = p["kp"], p["ki"], p["kd"], p["derivative_filter"]
    ts, lo, hi = m * dt, *limits
    on_y = p["derivative_on"] == "measurement"
    td, dist = p["disturbance_time"], p["disturbance"]
    x, integral, d = np.zeros(n), 0.0, 0.0
    before = 0.0  # the setpoint was 0 before time 0
    ys, us = np.empty(steps + 1), np.empty(steps + 1)
    u = 0.0
    for k in range(steps + 1):
        y = float(c @ x)
        if k % m == 0:
            e = r - y
            target = -y if on_y else e
            if kd:
                d = (tf * d + kd * (target - before)) / (tf + ts)
                before = target
            trial = integral + ki * ts * e
            v = kp * e + trial + d
            u = min(max(v, lo), hi)
            # Stop integrating while the actuator is at a limit and the error
            # pushes further into it.
            if not (p["anti_windup"] and v != u and (v - u) * e * ki > 0):
                integral = trial
        ys[k], us[k] = y, u
        if lag:
            j = k % lag
            applied, buf[j] = buf[j], u
        else:
            applied = u
        if k * dt >= td - 1e-12:
            applied += dist
        x = Ad @ x + Bd * applied
        if not abs(y) < 1e12:
            ys[k:], us[k:] = np.nan, np.nan
            break
    return np.arange(steps + 1) * dt, ys, us


def linear(p, ss, t, r):
    """Exact response of the continuous loop without limits or dead time."""
    A, B, C, _ = ss
    n = len(A)
    kp, ki, kd, tf = p["kp"], p["ki"], p["kd"], p["derivative_filter"]
    g = kd / tf if kd else 0.0
    follow = 0.0 if p["derivative_on"] == "measurement" else 1.0
    # States: plant, integral of the error, filtered derivative input.
    row = np.zeros(n + 2)  # u = row . state + ur r
    row[:n] = -(kp + g) * C[0]
    row[n], row[n + 1] = ki, -g
    ur = kp + g * follow
    M = np.zeros((n + 2, n + 2))
    M[:n, :n] = A
    M[:n] += B @ row[None, :]
    M[n, :n] = -C[0]
    if kd:
        M[n + 1, :n] = -C[0] / tf
        M[n + 1, n + 1] = -1 / tf
    else:
        M[n + 1, n + 1] = -1.0
    N = np.zeros((n + 2, 2))
    N[:n, 0], N[:n, 1] = B[:, 0] * ur, B[:, 0]
    N[n, 0] = 1
    N[n + 1, 0] = follow / tf if kd else 0
    H = np.vstack([np.concatenate([C[0], [0, 0]]), row])
    J = np.array([[0.0, 0.0], [ur, 0.0]])
    u = np.column_stack([np.full(len(t), r), np.where(t >= p["disturbance_time"] - 1e-12, p["disturbance"], 0.0)])
    y = lti.simulate(M, N, H, J, t[1] - t[0], u)
    keep = [i for i in range(n + 2) if (i != n or ki) and (i != n + 1 or kd)]
    return y[:, 0], y[:, 1], np.linalg.eigvals(M[np.ix_(keep, keep)])


def run(p, out):
    num, den = lti.rational(p["plant"], "s", p["constants"])
    if len(num) >= len(den):
        raise ex.ExprError("the plant must have more poles than zeros, so that its output cannot jump")
    kp, ki, kd, tf = p["kp"], p["ki"], p["kd"], p["derivative_filter"]
    if not (kp or ki or kd):
        raise ex.ExprError("at least one gain must be non-zero")
    if kd and not tf > 0:
        raise ex.ExprError("the derivative needs a filter time above zero")
    delay, ts, r = p["delay"], p["sample_time"], p["setpoint"]
    if r == 0 and p["disturbance"] == 0:
        raise ex.ExprError("give a setpoint or a disturbance")
    G = lti.LTI(num, den, delay=delay)
    cn, cd = np.array([kp]), np.array([1.0])
    if ki:
        cn, cd = np.polyadd(np.polymul(cn, [1, 0]), ki * cd), np.polymul(cd, [1, 0])
    if kd:
        cn, cd = np.polyadd(np.polymul(cn, [tf, 1]), np.polymul([kd, 0], cd)), np.polymul(cd, [tf, 1])
    C = lti.LTI(lti.trim(cn), lti.trim(cd), delay=ts / 2)
    L = lti.series(G, C)
    # The loop is broken at the plant input, where the derivative acts on y in either form.
    from system import margins
    T = margins(L, out)
    if T is None:
        raise ex.ExprError("the loop is not well posed")
    stable = T.stable()
    hz = L.grid(n=1500)
    h = L.jw(hz)
    ok = np.isfinite(h) & (np.abs(h) > 0)
    f = hz[ok] / (2 * np.pi)
    out.plot("Open loop", axis("frequency", "Hz", log=True), axis("gain", "dB"), [line("gain", f, 20 * np.log10(np.abs(h[ok]))),
             line("phase", f, lti.phase_deg(L, hz[ok], h[ok]), axis="y2", unit="deg")], y2=axis("phase", "deg"))
    if ts:
        out.assume("Margins of the sampled controller treat the hold as a dead time of half a sample.")
    if delay or ts:
        out.assume("Closed-loop stability is judged with dead time as an 8th order Pade approximation.")

    lo = p["minimum"] if p.get("minimum") is not None else -np.inf
    hi = p["maximum"] if p.get("maximum") is not None else np.inf
    if not lo < hi:
        raise ex.ExprError("the actuator's minimum must be below its maximum")
    duration = p.get("duration") or min(max(lti.horizon(T), lti.horizon(G) if G.stable() else 0) * (1.5 if p["disturbance"] else 1), 1e9)
    if p["disturbance"]:
        if p.get("disturbance_time") is None:
            p["disturbance_time"] = duration / 2
        if p["disturbance_time"] >= duration:
            raise ex.ExprError("the disturbance comes after the end of the simulation")
    else:
        p["disturbance_time"] = duration * 2
    ss = G.ss
    fast = np.abs(np.concatenate([G.poles, T.poles if stable else G.poles])).max()
    if not (delay or ts or np.isfinite(lo) or np.isfinite(hi)):
        steps = int(np.clip(duration * fast * 10, 4000, 40_000))
        if p["disturbance"]:  # a sample falls on the disturbance
            half = max(1, round(steps * p["disturbance_time"] / duration))
            steps = int(np.ceil(duration / (p["disturbance_time"] / half)))
            t = np.arange(steps + 1) * (p["disturbance_time"] / half)
        else:
            t = np.linspace(0, duration, steps + 1)
        y, u, poles = linear(p, ss, t, r)
        stable = bool(poles.real.max() < 0)
        out.metric("closed_loop_stable", int(stable), "", "1 when every closed-loop pole is in the left half plane")
        out.metric("time_step", t[1] - t[0], "s", "spacing of the output points (the response itself is exact)")
        out.assume("Linear loop without limits: the response is exact at the output points.")
    else:
        def pick(steps):
            base = duration / steps
            if ts:
                m = max(1, int(np.ceil(ts / base)))
                return ts / m, m
            if delay:
                return delay / max(1, int(np.ceil(delay / base))), 1
            return base, 1
        dt, m = pick(20_000)
        if duration / dt > 400_000:
            raise ex.ExprError("the simulation would need more than 400000 steps; shorten the duration or lengthen the sample time")
        t, y, u = march(p, ss, duration, dt, m, delay, r, (lo, hi))
        if not ts:
            t2, y2, _ = march(p, ss, duration, dt * 2, 1, delay if not delay else round(delay / dt / 2) * 2 * dt, r, (lo, hi))
            n = min(len(t2), len(t[::2]))
            if np.isfinite(y).all() and np.isfinite(y2).all():
                err = np.abs(y[::2][:n] - y2[:n]).max() / max(np.abs(y).max(), 1e-300)
                out.metric("time_step_change", err, "", "largest relative change of the output when the time step is doubled")
                if err > 0.01:
                    out.warn(f"the result still changes by {100 * err:.1f} % with the time step; shorten the duration")
        out.metric("time_step", dt, "s", "simulation step")
        if delay and abs(round(delay / dt) * dt - delay) > 1e-9 * delay:
            out.warn(f"the dead time was rounded to {round(delay / dt) * dt:g} s")
        out.assume("The controller is a sampled PID" + (f" with a period of {ts:g} s." if ts else " with a period equal to the simulation step, close to a continuous one."))
    if not np.isfinite(y).all():
        out.warn("the output grew without bound and the simulation was cut short")
    good = np.isfinite(y)
    series = [line("setpoint", t[good], np.full(good.sum(), r), "dashed"), line("output", t[good], y[good])]
    out.plot("Output", axis("time", "s"), axis("output"), series)
    out.plot("Actuator", axis("time", "s"), axis("controller output"), [line("controller output", t[good], u[good])])
    write_csv("response.csv", ["time [s]", "output", "controller output"], [t, y, u])
    if not stable:
        out.warn("the closed loop is not stable")
    if not good.all():
        return
    first = t < p["disturbance_time"]
    tt, yy = t[first], y[first]
    if r and len(tt) > 2:
        for k, v in lti.step_metrics(tt, yy, r).items():
            unit = {"rise_time": "s", "settling_time": "s", "peak_time": "s", "overshoot": "%"}.get(k, "")
            out.metric(k, v, unit, {"rise_time": "time from 10 % to 90 % of the setpoint", "settling_time": "time after which the output stays within 2 % of the setpoint",
                                    "overshoot": "overshoot over the setpoint", "peak": "largest output before the disturbance", "peak_time": "time of that peak"}[k])
        out.metric("steady_error", r - yy[-1], "", "setpoint minus output at the end (before any disturbance)")
        e = np.abs(r - yy)
        out.metric("iae", np.sum((e[1:] + e[:-1]) / 2 * np.diff(tt)), "s", "integral of the absolute error (output units times seconds)")
    if p["disturbance"]:
        after = y[~first]
        base = yy[-1]
        out.metric("disturbance_deviation", np.abs(after - base).max(), "", "largest deviation after the disturbance")
        out.metric("final_error", r - y[-1], "", "setpoint minus output at the very end")
    out.metric("actuator_max", u.max(), "", "largest controller output")
    out.metric("actuator_min", u.min(), "", "smallest controller output")
    if np.isfinite(lo) or np.isfinite(hi):
        held = np.mean((u >= hi) | (u <= lo))
        out.metric("saturated_fraction", held, "", "part of the time at an actuator limit")


if __name__ == "__main__":
    main(run)
