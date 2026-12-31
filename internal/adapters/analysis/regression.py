import numpy as np

import fitting
from crimson_out import main


def run(p, out):
    d = fitting.Data(p, out)
    deg = p["degree"]
    if deg > 1 and len(d.x) > 1:
        raise ValueError("a polynomial needs a single x column")
    names, units, cols = [], [], []
    if p["intercept"]:
        names.append("intercept")
        units.append(d.yunit)
        cols.append(np.ones(d.n))
    if len(d.x) == 1:
        n, u, _ = d.x[0]
        for k in range(1, deg + 1):
            names.append("slope" if k == 1 else f"coefficient_{k}")
            units.append(fitting.ratio(d.yunit, u, k))
            cols.append(d.X[0] ** k)
    else:
        for (n, u, _), x in zip(d.x, d.X):
            names.append(f"slope_{fitting.metric_name(n)}")
            units.append(fitting.ratio(d.yunit, u))
            cols.append(x)
    A = np.column_stack(cols)
    k = A.shape[1]
    if d.n < k or (d.n == k and d.s is None):
        raise ValueError(f"{d.n} points cannot determine {k} coefficients and their uncertainty")
    w = 1 / d.s if d.s is not None else np.ones(d.n)
    Aw = A * w[:, None]
    # Scale the columns so that high powers do not spoil the conditioning.
    scale = np.linalg.norm(Aw, axis=0)
    if (scale == 0).any():
        raise ValueError("an x column is zero everywhere")
    U, s, Vt = np.linalg.svd(Aw / scale, full_matrices=False)
    if s[-1] < s[0] * 1e-13:
        raise ValueError("the x columns are linearly dependent, so the coefficients are not determined")
    b = (Vt.T @ ((U.T @ (d.y * w)) / s)) / scale
    inv = (Vt.T / s ** 2) @ Vt / np.outer(scale, scale)
    r = d.y - A @ b
    dof = d.n - k
    scaled = d.s is None or not p["absolute"]
    if scaled and dof == 0:
        raise ValueError("no degrees of freedom are left to estimate the scatter")
    cov = inv * (np.sum((r * w) ** 2) / dof if scaled else 1.0)
    r, se, t = fitting.summary(d, out, names, units, b, cov, A @ b, p, scaled)
    if s[0] / s[-1] > 1e8:
        out.warn(f"the fit is ill-conditioned (condition number {s[0] / s[-1]:.1g}); use a lower degree or shift x")

    def curve(g):
        G = np.column_stack(([np.ones(len(g))] if p["intercept"] else []) + [g ** j for j in range(1, deg + 1)])
        return G @ b, np.sqrt(np.maximum(np.einsum("ij,jk,ik->i", G, cov, G), 0))
    fitting.plots(d, out, r, curve, t, "Data and fitted line" if deg == 1 else f"Data and fitted polynomial of degree {deg}")


if __name__ == "__main__":
    main(run)
