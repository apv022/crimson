import numpy as np
from scipy import linalg, optimize

from crimson_out import axis, line, main
from linear import read_matrix, read_rhs, report


def run(p, out):
    A = read_matrix(p, "a", "a_file", "the matrix A")
    m, n = A.shape
    b = read_rhs(p, m)
    if b.shape[1] != 1:
        raise ValueError("least squares takes one right-hand side at a time")
    if m * n > 25_000_000:
        raise ValueError("the problem is too large (at most 25 million entries)")
    sv = linalg.svdvals(A)
    tol = sv[0] * max(m, n) * np.finfo(float).eps
    rank = int((sv > tol).sum())
    if p["nonnegative"]:
        x, _ = optimize.nnls(A, b[:, 0])
        out.text_metric("method", "non-negative least squares (active set)")
    else:
        x = linalg.lstsq(A, b[:, 0], cond=max(m, n) * np.finfo(float).eps)[0]
        out.text_metric("method", "singular value decomposition")
    x = x[:, None]
    out.metric("rows", m, "", "equations")
    out.metric("columns", n, "", "unknowns")
    out.metric("rank", rank, "", "numerical rank of A")
    out.metric("condition_number", sv[0] / sv[-1] if sv[-1] > 0 else float("inf"), "", "2-norm condition number of A")
    r = (b - A @ x)[:, 0]
    out.metric("rms_residual", np.sqrt(np.mean(r ** 2)), "", "root mean square residual")
    g = np.linalg.norm(A.T @ r) / (sv[0] * np.linalg.norm(r) or 1.0)
    if not p["nonnegative"]:
        out.metric("optimality", g if np.linalg.norm(r) > tol else 0.0, "", "norm of A^T r over the norms of A and r; near zero at a least-squares solution")
    report(out, A, x, b, sv)
    if rank < n:
        out.warn(f"A has rank {rank} but {n} unknowns: many solutions fit equally well and this is the one of smallest norm")
    elif m > n and not p["nonnegative"]:
        s2 = r @ r / (m - n)
        _, s, vt = np.linalg.svd(A, full_matrices=False)
        se = np.sqrt(s2 * ((vt.T / s) ** 2).sum(axis=1))
        out.table("Estimates", ["unknown", "value", "standard error"], [[f"x_{i + 1}", x[i, 0], se[i]] for i in range(min(n, 2000))])
        if n <= 20:
            for i in range(n):
                out.metric(f"x_{i + 1}_se", se[i], "", f"standard error of x_{i + 1}")
        out.assume("Standard errors assume independent errors of equal size in b.")
    i = np.arange(1, m + 1)
    out.plot("Residuals", axis("equation"), axis("b - A x"), [line("residual", i, r, "points")])


if __name__ == "__main__":
    main(run)
