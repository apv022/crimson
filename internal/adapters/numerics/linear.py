import numpy as np
from scipy import linalg

import crimson_expr as ex
from crimson_data import load, load_matrix
from crimson_out import axis, line, main, show_matrix, write_csv


def read_matrix(p, text, file, what):
    if p.get(file):
        return load_matrix(p[file], what)
    if not str(p.get(text) or "").strip():
        raise ValueError(f"give {what} as text or as a CSV file")
    return ex.matrix(p[text], p["constants"], what)


def read_rhs(p, rows):
    if p.get("b_file"):
        if p.get("b_column"):
            _, _, b = load(p["b_file"]).column(p["b_column"])
            b = b[:, None]
        else:
            b = load_matrix(p["b_file"], "b")
    elif str(p.get("b") or "").strip():
        b = ex.matrix(p["b"], p["constants"], "b")
    else:
        raise ValueError("give the right-hand side b as text or as a CSV file")
    if b.shape[0] == 1 and rows > 1:
        b = b.T
    if b.shape[0] != rows:
        raise ValueError(f"A has {rows} rows but b has {b.shape[0]}")
    if not np.isfinite(b).all():
        raise ValueError("b has an entry that is empty or not a number")
    return b


def report(out, A, x, b, sv, name="x"):
    r = b - A @ x
    bn = np.linalg.norm(b)
    out.metric("residual_norm", np.linalg.norm(r), "", "2-norm of b - A x")
    out.metric("relative_residual", np.linalg.norm(r) / bn if bn else np.linalg.norm(r), "", "residual norm over the norm of b")
    if x.size <= 40:
        for j in range(x.shape[1]):
            for i in range(x.shape[0]):
                key = f"{name}_{i + 1}" if x.shape[1] == 1 else f"{name}_{i + 1}_{j + 1}"
                out.metric(key, x[i, j], "", f"solution component {i + 1}")
    heads = ["index"] + ([name] if x.shape[1] == 1 else [f"{name} for b{j + 1}" for j in range(x.shape[1])])
    out.table("Solution", heads, [[i + 1, *x[i]] for i in range(min(len(x), 2000))])
    i = np.arange(1, len(x) + 1)
    style = "points" if len(x) <= 60 else ""
    out.plot("Solution components", axis("index"), axis(name), [line(heads[j + 1], i, x[:, j], style) for j in range(min(x.shape[1], 8))])
    out.plot("Singular values", axis("index"), axis("singular value", log=bool((sv > 0).all())), [line("singular value", np.arange(1, len(sv) + 1), sv, "points")])
    show_matrix(out, "Matrix A", A, "A(i,j)")
    write_csv("solution.csv", heads, [i] + [x[:, j] for j in range(x.shape[1])])


def run(p, out):
    A = read_matrix(p, "a", "a_file", "the matrix A")
    m, n = A.shape
    if m != n:
        raise ValueError(f"A is {m} by {n}; a linear system needs a square matrix (use least squares for a rectangular one)")
    if n > 5000:
        raise ValueError("dense systems up to 5000 unknowns are supported")
    b = read_rhs(p, m)
    sv = linalg.svdvals(A)
    eps = np.finfo(float).eps
    rank = int((sv > sv[0] * n * eps).sum()) if sv[0] > 0 else 0
    if rank < n:
        raise ValueError(f"A is singular to working precision (rank {rank} of {n}), so there is no unique solution")
    cond = sv[0] / sv[-1]
    symmetric = np.allclose(A, A.T, rtol=1e-12, atol=0)
    method = p["method"]
    definite = False
    if method in ("auto", "cholesky") and symmetric:
        try:
            c = linalg.cho_factor(A)
            definite = True
        except linalg.LinAlgError:
            pass
    if method == "cholesky" and not definite:
        raise ValueError("Cholesky needs a symmetric positive definite matrix, and this one is not")
    if definite:
        used, x = "Cholesky", linalg.cho_solve(c, b)
        sign, logdet = 1.0, 2 * np.log(np.diag(c[0])).sum()
    elif method == "qr":
        q, r = linalg.qr(A)
        used, x = "QR", linalg.solve_triangular(r, q.T @ b)
        sign, logdet = np.linalg.slogdet(A)
    else:
        used, x = "LU with partial pivoting", linalg.lu_solve(linalg.lu_factor(A), b)
        sign, logdet = np.linalg.slogdet(A)
    out.text_metric("method", used, "factorisation used")
    out.metric("size", n, "", "number of unknowns")
    out.metric("condition_number", cond, "", "2-norm condition number of A")
    out.metric("determinant", sign * np.exp(logdet) if abs(logdet) < 700 else float("nan"), "", "determinant of A (null when it overflows)")
    backward = np.linalg.norm(b - A @ x) / (sv[0] * np.linalg.norm(x) + np.linalg.norm(b) or 1.0)
    out.metric("relative_error_bound", cond * max(backward, eps), "", "estimated bound on the relative error of x: condition number times backward error")
    report(out, A, x, b, sv)
    if cond > 1e10:
        out.warn(f"A is ill-conditioned (condition number {cond:.2g}): about {max(0, 16 - np.log10(cond)):.0f} significant digits of x can be trusted")


if __name__ == "__main__":
    main(run)
