"""Optional SciPy solver for Crimson mass-spring scenes.

Reads a scene as JSON on stdin and writes {"ok", "t", "pos", "vel"} to stdout.
Crimson's built-in RK4 integrator is the default; this process is used only
when a scene sets "solver": "scipy".
"""
import json
import math
import sys


def main():
    scene = json.loads(sys.stdin.read())
    try:
        import numpy as np
        from scipy.integrate import solve_ivp
    except ImportError:
        print(json.dumps({"ok": False, "missing": True}))
        return 0

    masses = scene["masses"]
    n = len(masses)
    index = {"wall": -1}
    for i, m in enumerate(masses):
        index[m["name"]] = i
    m = np.array([float(x["mass"]) for x in masses])
    links = [(index[s["a"]], index[s["b"]], float(s.get("k", 0)), float(s.get("c", 0))) for s in scene.get("springs", [])]
    drive = scene.get("drive") or {}
    target = index.get(drive.get("target"), -1) if drive.get("amplitude") else -1
    amp = float(drive.get("amplitude", 0) or 0)
    omega = 2 * math.pi * float(drive.get("frequency", 0) or 0)

    def rhs(t, y):
        x, v = y[:n], y[n:]
        f = np.zeros(n)
        for a, b, k, c in links:
            xa = x[a] if a >= 0 else 0.0
            xb = x[b] if b >= 0 else 0.0
            va = v[a] if a >= 0 else 0.0
            vb = v[b] if b >= 0 else 0.0
            fb = -k * (xb - xa) - c * (vb - va)
            if b >= 0:
                f[b] += fb
            if a >= 0:
                f[a] -= fb
        if target >= 0:
            f[target] += amp * math.sin(omega * t)
        return np.concatenate([v, f / m])

    duration = float(scene["duration"])
    dt = float(scene["dt"])
    steps = max(1, round(duration / dt))
    t_eval = np.linspace(0.0, steps * dt, steps + 1)
    y0 = [float(x.get("x0", 0)) for x in masses] + [float(x.get("v0", 0)) for x in masses]
    sol = solve_ivp(rhs, (0.0, t_eval[-1]), y0, method="DOP853", t_eval=t_eval, rtol=1e-9, atol=1e-11)
    if not sol.success:
        print(json.dumps({"ok": False, "error": "SciPy integration failed: " + str(sol.message)}))
        return 0
    if not np.all(np.isfinite(sol.y)):
        print(json.dumps({"ok": False, "error": "SciPy integration produced a non-finite state"}))
        return 0
    print(json.dumps({
        "ok": True,
        "t": sol.t.tolist(),
        "pos": sol.y[:n].tolist(),
        "vel": sol.y[n:].tolist(),
    }))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as error:  # report, never crash silently
        print(json.dumps({"ok": False, "error": f"{type(error).__name__}: {error}"}))
        sys.exit(0)
