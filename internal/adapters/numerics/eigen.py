import numpy as np
from scipy import linalg

from crimson_out import axis, line, main, show_matrix, write_csv
from linear import read_matrix


def run(p, out):
    A = read_matrix(p, "a", "a_file", "the matrix A")
    n = A.shape[0]
    if A.shape[1] != n:
        raise ValueError(f"A is {n} by {A.shape[1]}; eigenvalues need a square matrix")
    if n > 3000:
        raise ValueError("dense matrices up to 3000 by 3000 are supported")
    B = None
    if p.get("b_file") or str(p.get("b") or "").strip():
        B = read_matrix(p, "b", "b_file", "the matrix B")
        if B.shape != A.shape:
            raise ValueError(f"B must be {n} by {n} like A")
    sym = np.allclose(A, A.T, rtol=1e-12, atol=0) and (B is None or np.allclose(B, B.T, rtol=1e-12, atol=0))
    if sym and B is not None:
        try:
            linalg.cholesky(B)
        except linalg.LinAlgError:
            sym = False
    if sym:
        w, v = linalg.eigh(A, B)
    else:
        w, v = linalg.eig(A, B)
        order = np.lexsort((w.imag, w.real))
        w, v = w[order], v[:, order]
    infinite = int((~np.isfinite(w)).sum())
    if infinite:
        out.warn(f"{infinite} eigenvalue(s) are infinite because B is singular")
        keep = np.isfinite(w)
        w, v = w[keep], v[:, keep]
    if not len(w):
        raise ValueError("no finite eigenvalues")
    BV = v if B is None else B @ v
    res = np.linalg.norm(A @ v - BV * w, axis=0) / ((np.linalg.norm(A, 2) or 1) * np.linalg.norm(v, axis=0))
    complex_pairs = bool(np.abs(w.imag).max() > 1e-12 * max(np.abs(w).max(), 1e-300)) if np.iscomplexobj(w) else False
    out.metric("size", n, "", "matrix size")
    out.text_metric("method", "symmetric (real eigenvalues, orthogonal vectors)" if sym else "general")
    out.metric("spectral_radius", np.abs(w).max(), "", "largest absolute eigenvalue")
    out.metric("max_residual", res.max(), "", "largest relative residual of A v = lambda B v")
    out.metric("complex_count", int((np.abs(np.imag(w)) > 1e-12 * max(np.abs(w).max(), 1e-300)).sum()), "", "eigenvalues with an imaginary part")
    k = np.arange(1, len(w) + 1)
    for i in range(min(len(w), 20)):
        out.metric(f"lambda_{i + 1}", w[i].real, "", f"eigenvalue {i + 1} (ascending real part)")
        if complex_pairs:
            out.metric(f"lambda_{i + 1}_imag", w[i].imag, "", f"imaginary part of eigenvalue {i + 1}")
    heads, cols = ["index", "real", "imaginary"], [k, np.real(w), np.imag(w)]
    if p["meaning"] == "omega_squared":
        if complex_pairs:
            raise ValueError("the eigenvalues are complex, so they are not squared natural frequencies")
        low = w.real.min()
        if low < -1e-9 * np.abs(w).max():
            out.warn("a negative eigenvalue means an unstable mode; its frequency is shown as 0")
        f = np.sqrt(np.clip(w.real, 0, None)) / (2 * np.pi)
        for i in range(min(len(f), 20)):
            out.metric(f"f_{i + 1}", f[i], "Hz", f"natural frequency {i + 1}")
        heads.append(("frequency", "Hz"))
        cols.append(f)
        out.assume("K and M are in SI units, so eigenvalues are squared angular frequencies in rad^2/s^2.")
    out.table("Eigenvalues", heads, [list(r) for r in zip(*[c[:2000] for c in cols])])
    if complex_pairs:
        out.plot("Eigenvalues in the complex plane", axis("real part"), axis("imaginary part"), [line("eigenvalues", np.real(w), np.imag(w), "points")], equal=True)
    else:
        out.plot("Eigenvalues", axis("index"), axis("eigenvalue"), [line("eigenvalue", k, w.real, "points")])
    vr = np.real(v)
    vr = vr / np.where(np.abs(vr).max(axis=0) == 0, 1, np.abs(vr).max(axis=0))
    if n > 1:
        dofs = np.arange(1, n + 1)
        out.plot("Eigenvectors (largest entry 1)" + (", real part" if complex_pairs else ""), axis("component"), axis("relative size"),
                 [line(f"mode {i + 1}", dofs, vr[:, i]) for i in range(min(6, vr.shape[1]))])
    show_matrix(out, "Matrix A", A, "A(i,j)")
    write_csv("eigenvalues.csv", [h if isinstance(h, str) else f"{h[0]} [{h[1]}]" for h in heads], cols)
    if len(w) <= 200:
        write_csv("eigenvectors.csv", [f"v{i + 1}" for i in range(vr.shape[1])], [vr[:, i] for i in range(vr.shape[1])])


if __name__ == "__main__":
    main(run)
