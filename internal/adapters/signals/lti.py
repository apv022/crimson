"""Linear time-invariant systems for the signals adapter."""
import ast

import numpy as np
from scipy import linalg, optimize, signal

import crimson_expr as ex


def trim(p):
    """Drop leading zeros. Small coefficients stay: with fast time constants
    they are real."""
    p = np.atleast_1d(np.asarray(p, dtype=float))
    nz = np.nonzero(p)[0]
    return p[nz[0]:] if len(nz) else np.zeros(1)


def total(a, b):
    """Polynomial sum, with rounding left over from cancellation removed."""
    s, size = np.polyadd(a, b), np.polyadd(np.abs(a), np.abs(b))
    s[np.abs(s) < 4e-15 * size] = 0
    return s


def rational(text, var, consts):
    """Numerator and denominator of a ratio of polynomials in s or z, worked
    out from the checked syntax tree."""
    if var in consts:
        raise ex.ExprError(f"{var!r} is the transform variable and cannot be a constant")
    tree = ex.parse(text, set(consts) | {var})

    def add(a, b, sign):
        if len(a[1]) == len(b[1]) and np.allclose(a[1], b[1], rtol=1e-13, atol=0):
            return total(a[0], sign * b[0]), a[1]
        return total(np.polymul(a[0], b[1]), sign * np.polymul(b[0], a[1])), np.polymul(a[1], b[1])

    def build(node):
        if var not in ex.names_in(node):
            v = float(ex.compile_np(node)(consts))
            if not np.isfinite(v):
                raise ex.ExprError("a coefficient is not finite")
            return np.array([v]), np.array([1.0])
        if isinstance(node, ast.Name):
            return np.array([1.0, 0.0]), np.array([1.0])
        if isinstance(node, ast.UnaryOp):
            n, d = build(node.operand)
            return (-n if isinstance(node.op, ast.USub) else n), d
        if isinstance(node, ast.BinOp):
            a = build(node.left)
            if isinstance(node.op, ast.Pow):
                if ex.names_in(node.right) & {var}:
                    raise ex.ExprError(f"{var} cannot appear in an exponent")
                k = float(ex.compile_np(node.right)(consts))
                if k != int(k) or abs(k) > 50:
                    raise ex.ExprError(f"powers of {var} must be whole numbers up to 50")
                n, d = np.array([1.0]), np.array([1.0])
                for _ in range(abs(int(k))):
                    n, d = np.polymul(n, a[0]), np.polymul(d, a[1])
                return (n, d) if k >= 0 else (d, n)
            b = build(node.right)
            if isinstance(node.op, ast.Add):
                return add(a, b, 1)
            if isinstance(node.op, ast.Sub):
                return add(a, b, -1)
            if isinstance(node.op, ast.Mult):
                return np.polymul(a[0], b[0]), np.polymul(a[1], b[1])
            return np.polymul(a[0], b[1]), np.polymul(a[1], b[0])
        raise ex.ExprError(f"only + - * / and whole powers of {var} are allowed (enter dead time as the delay)")

    n, d = build(tree)
    n, d = trim(n), trim(d)
    if not np.any(d):
        raise ex.ExprError("the denominator is zero")
    if len(d) > 101 or len(n) > 101:
        raise ex.ExprError("systems up to order 100 are supported")
    return n / d[0], d / d[0]


class LTI:
    """One channel: num/den or A, B, C, D, with dead time. dt 0 is continuous."""

    def __init__(self, num=None, den=None, ss=None, dt=0.0, delay=0.0):
        self.dt, self.delay = dt, delay
        self.num, self.den, self._ss = num, den, ss
        if ss is None:
            if len(num) > len(den):
                raise ex.ExprError("the numerator has a higher degree than the denominator, which no physical system has")
            self.poles, self.zeros = np.roots(den), np.roots(num) if np.any(num) else np.array([])
        else:
            A, B, C, D = ss
            self.poles = linalg.eigvals(A) if len(A) else np.array([])
            n = len(A)
            M = np.block([[A, B], [C, D]])
            N = np.zeros_like(M)
            N[:n, :n] = np.eye(n)
            z = linalg.eigvals(M, N)
            z = z[np.isfinite(z)]
            self.zeros = z[np.abs(z) < 1e8 * max(1.0, np.abs(self.poles).max() if n else 1.0)]
            self.num, self.den = signal.ss2tf(A, B, C, D)
            self.num = self.num[0]
            if D[0, 0] == 0:
                self.num[0] = 0  # leaves rounding there otherwise
            self.num = trim(self.num)

    @property
    def ss(self):
        if self._ss is None:
            if len(self.den) == 1:
                z = np.zeros
                self._ss = z((0, 0)), z((0, 1)), z((1, 0)), np.array([[self.num[0] / self.den[0]]])
            else:
                self._ss = signal.tf2ss(self.num, self.den)
        return self._ss

    def at(self, x):
        """Transfer function without dead time at complex points x."""
        x = np.atleast_1d(x)
        if self._ss is not None and len(self._ss[0]) > 0 and self._from_ss():
            A, B, C, D = self._ss
            eye = np.eye(len(A))
            out = np.empty(len(x), dtype=complex)
            for i in range(0, len(x), 2000):
                part = x[i:i + 2000]
                try:
                    v = np.linalg.solve(part[:, None, None] * eye - A, np.broadcast_to(B, (len(part), *B.shape)))
                    out[i:i + 2000] = (C @ v + D)[:, 0, 0]
                except np.linalg.LinAlgError:
                    out[i:i + 2000] = np.nan
            return out
        with np.errstate(all="ignore"):
            return np.polyval(self.num, x) / np.polyval(self.den, x)

    def _from_ss(self):
        return getattr(self, "keep_ss", False)

    def jw(self, w):
        w = np.atleast_1d(np.asarray(w, dtype=float))
        x = np.exp(1j * w * self.dt) if self.dt else 1j * w
        return self.at(x) * (np.exp(-1j * w * self.delay) if self.delay else 1.0)

    def dc(self):
        v = self.at(np.array([1.0 + 0j if self.dt else 0j]))[0]
        return v.real if np.isfinite(v) else np.inf

    def stable(self):
        if not len(self.poles):
            return True
        if self.dt:
            return bool(np.abs(self.poles).max() < 1 - 1e-9)
        # Each pole by its own size: a slow one next to a fast one still counts.
        return bool((self.poles.real < -1e-10 * np.abs(self.poles)).all())

    def rates(self):
        """Natural frequencies of poles and zeros in rad/s."""
        v = np.concatenate([self.poles, self.zeros]).astype(complex)
        if self.dt:
            v = v[np.abs(v) > 1e-9]
            v = np.log(v) / self.dt
        r = np.abs(v)
        return r[r > 1e-15 * (r.max() if len(r) and r.max() > 0 else 1)]

    def grid(self, lo=None, hi=None, n=6000):
        """Angular frequencies covering every feature, denser at resonances."""
        r = self.rates()
        if self.delay:
            r = np.append(r, 1 / self.delay)
        if not len(r):
            r = np.array([1.0])
        lo = lo or r.min() * 1e-2
        hi = hi or r.max() * 1e2
        if self.dt:
            hi = min(hi, np.pi / self.dt)
            lo = min(lo, hi * 1e-3)
        w = [np.geomspace(lo, hi, n)]
        near = 1 + np.concatenate([-np.geomspace(1e-7, 0.3, 60), [0], np.geomspace(1e-7, 0.3, 60)])
        for x in np.unique(r)[:60]:
            w.append(x * near)
        if self.delay:
            w.append(np.linspace(lo, min(hi, 40 / self.delay), 4000))
        w = np.unique(np.concatenate(w))
        return w[(w >= lo) & (w <= hi)]


def series(a, b):
    return LTI(trim(np.polymul(a.num, b.num)), trim(np.polymul(a.den, b.den)), dt=a.dt, delay=a.delay + b.delay)


def pade(delay, n=8):
    """All-pass approximation of a dead time."""
    from math import factorial
    c = [factorial(2 * n - k) * factorial(n) / (factorial(2 * n) * factorial(k) * factorial(n - k)) for k in range(n + 1)]
    num = np.array([c[k] * (-delay) ** k for k in range(n, -1, -1)])
    den = np.array([c[k] * delay ** k for k in range(n, -1, -1)])
    return num, den


def feedback(L):
    """L/(1+L); dead time is replaced by a Pade approximation."""
    n, d = L.num, L.den
    if L.delay:
        if L.dt:
            k = int(round(L.delay / L.dt))
            d = np.concatenate([d, np.zeros(k)])
        else:
            pn, pd = pade(L.delay)
            n, d = np.polymul(n, pn), np.polymul(d, pd)
    den = np.polyadd(d, n)
    if len(n) == len(d) and abs(d[0] + n[0]) < 1e-12 * abs(d[0]):
        raise ex.ExprError("the loop is not well posed (1 + L is zero at high frequency)")
    return LTI(trim(n) / den[0], den / den[0], dt=L.dt)


def crossings(f, w):
    """Zeros of f between grid points, refined."""
    y = f(w)
    out = []
    for i in np.nonzero(np.isfinite(y[:-1]) & np.isfinite(y[1:]) & (np.sign(y[:-1]) != np.sign(y[1:])))[0]:
        if y[i] == 0:
            out.append(w[i])
        elif y[i + 1] != 0:
            out.append(optimize.brentq(lambda v: float(f(np.array([v]))[0]), w[i], w[i + 1], xtol=1e-14 * w[i], rtol=1e-14))
    return np.array(out)


def margins(L):
    """Every gain and phase crossover of a loop gain L (negative feedback)."""
    w = L.grid()
    # Beyond the poles and zeros the gain is a straight line in the Bode plot.
    # Follow it until it crosses 1: a weak integrator crosses far below every
    # pole, a high gain far above.
    low, high = [], []
    x, g = w[0], abs(L.jw(w[0])[0])
    while g < 1 and len(low) < 60:
        x, before = x / 10, g
        g = abs(L.jw(x)[0])
        if not g > 1.5 * before:
            break
        low.append(x)
    x, g = w[-1], abs(L.jw(w[-1])[0])
    while not L.dt and g > 1 and len(high) < 60:
        x, before = x * 10, g
        g = abs(L.jw(x)[0])
        if not g < before / 1.5:
            break
        high.append(x)
    if low or high:
        ends = [np.geomspace(low[-1], w[0], 200 * len(low))[:-1]] if low else []
        ends.append(w)
        if high:
            ends.append(np.geomspace(w[-1], high[-1], 200 * len(high))[1:])
        w = np.concatenate(ends)
    scale = np.abs(L.jw(w))
    gains, phases = [], []
    d = L.dc()
    if np.isfinite(d) and d < 0:
        gains.append((0.0, -1 / d))
    for x in crossings(lambda v: L.jw(v).imag / np.abs(L.jw(v)), w):
        h = L.jw(x)[0]
        # A jump of the phase through a pole on the axis is not a crossover.
        if h.real < 0 and abs(h.imag) < 1e-6 * abs(h) and 1e-12 < abs(h) < 1e12:
            gains.append((x, 1 / abs(h)))
    if L.dt:
        h = L.jw(np.pi / L.dt)[0]
        if np.isfinite(h) and h.real < 0 and abs(h.imag) < 1e-9 * abs(h):
            gains.append((np.pi / L.dt, 1 / abs(h)))
    for x in crossings(lambda v: np.log(np.abs(L.jw(v))), w):
        h = L.jw(x)[0]
        if abs(abs(h) - 1) < 1e-6:
            phases.append((x, (np.degrees(np.angle(-h)))))
    return gains, phases, scale


def phase_deg(sys, w, h):
    """Continuous phase in degrees, anchored to the low-frequency slope."""
    ph = np.degrees(np.unwrap(np.angle(h)))
    if sys.dt or not len(ph):
        return ph
    rates = np.abs(sys.poles)
    tiny = 1e-15 * max(rates.max() if len(rates) else 1, 1e-300)
    n = int((np.abs(sys.poles) <= tiny).sum()) - int((np.abs(sys.zeros) <= tiny).sum())
    guess = -90.0 * n
    return ph + 360 * np.round((guess - ph[0]) / 360)


def discretise(A, B, dt):
    """Exact one-step matrices for inputs held over dt."""
    n = len(A)
    S, T = linalg.matrix_balance(A, permute=False)  # A = T S T^-1, T diagonal
    s = np.diag(T)
    Bs = B / s[:, None]
    w, V = linalg.eig(S)
    if np.linalg.cond(V) < 1e6:
        # Mode by mode, which stays accurate when time constants are far apart.
        z = w * dt
        with np.errstate(all="ignore"):
            hold = np.where(z == 0, 1, np.expm1(z) / np.where(z == 0, 1, z)) * dt
        Vi = np.linalg.inv(V)
        Ad, Bd = ((V * np.exp(z)) @ Vi).real, ((V * hold) @ (Vi @ Bs)).real
    else:
        M = np.zeros((n + B.shape[1],) * 2)
        M[:n, :n], M[:n, n:] = S * dt, Bs * dt
        E = linalg.expm(M)
        Ad, Bd = E[:n, :n], E[:n, n:]
    return Ad * s[:, None] / s, Bd * s[:, None]


def simulate(A, B, C, D, dt, u, x0=None):
    """Exact response to inputs held between samples."""
    n = len(A)
    x = np.zeros(n) if x0 is None else np.asarray(x0, dtype=float)
    if n == 0:
        return u @ D.T
    Ad, Bd = discretise(A, B, dt)
    out = np.empty((len(u), C.shape[0]))
    for k in range(len(u)):
        out[k] = C @ x + D @ u[k]
        x = Ad @ x + Bd @ u[k]
    return out


def horizon(sys):
    """A duration that shows the response of a system."""
    p = sys.poles.astype(complex)
    if sys.dt:
        p = p[np.abs(p) > 1e-9]
        p = np.log(p) / sys.dt
    if not len(p):
        return max(1.0, 5 * sys.delay)
    big = np.abs(p).max()
    if big == 0:
        return 10.0 + 5 * sys.delay
    slow = np.abs(p.real)
    decaying = slow[slow > 1e-10 * np.abs(p)]
    t = 7 / decaying.min() if len(decaying) else 0
    osc = np.abs(p.imag)
    if t == 0:
        t = 10 * 2 * np.pi / (osc[osc > 1e-9 * big].min() if (osc > 1e-9 * big).any() else big)
    if p.real.max() > 1e-6 * big:  # unstable: a few time constants of growth
        t = min(t, 7 / p.real.max())
    return float(t + 3 * sys.delay)


def time_grid(sys, duration):
    if sys.dt:
        n = int(np.ceil(duration / sys.dt)) + 1
        if n > 200_000:
            raise ex.ExprError("too many samples; shorten the duration")
        return np.arange(max(n, 2)) * sys.dt
    fast = np.abs(sys.poles).max() if len(sys.poles) else 1 / duration
    n = int(np.clip(duration * fast * 8, 2000, 40_000))
    return np.linspace(0, duration, n + 1)


def step_and_impulse(sys, t):
    A, B, C, D = sys.ss
    if sys.dt:
        k = int(round(sys.delay / sys.dt))
        num, den = sys.num, sys.den
        b = np.concatenate([np.zeros(len(den) - len(num)), num])
        u = np.ones(len(t))
        s = signal.lfilter(b, den, u)
        i = np.zeros(len(t))
        i[0] = 1
        i = signal.lfilter(b, den, i)
        shift = lambda y: np.concatenate([np.zeros(k), y])[:len(t)]
        return shift(s), shift(i)
    n = len(A)
    dt = t[1] - t[0]
    s = simulate(A, B, C, D, dt, np.ones((len(t), 1)))[:, 0]
    i = simulate(A, B, C, D, dt, np.zeros((len(t), 1)), B[:, 0] if n else None)[:, 0]
    if sys.delay:
        late = lambda y: np.where(t < sys.delay, 0, np.interp(t - sys.delay, t, y))
        s, i = late(s), late(i)
    return s, i


def step_metrics(t, y, final, start=0.0, band=0.02):
    """Rise time (10 to 90 %), overshoot, settling time and peak of a step."""
    span = final - start
    z = (y - start) / span
    out = {}

    def first(level):
        i = np.nonzero(z >= level)[0]
        if not len(i):
            return np.nan
        k = i[0]
        return t[0] if k == 0 else t[k - 1] + (level - z[k - 1]) / (z[k] - z[k - 1]) * (t[k] - t[k - 1])
    out["rise_time"] = first(0.9) - first(0.1)
    k = int(np.argmax(z))
    peak, tp = z[k], t[k]
    if 0 < k < len(z) - 1:
        a, b, c = z[k - 1], z[k], z[k + 1]
        q = a - 2 * b + c
        if q < 0:
            d = 0.5 * (a - c) / q
            peak, tp = b - 0.25 * (a - c) * d, t[k] + d * (t[1] - t[0])
    out["overshoot"] = max(0.0, 100 * (peak - 1))
    if out["overshoot"] < 1e-6:
        out["overshoot"] = 0.0
    out["peak"], out["peak_time"] = start + peak * span, tp
    outside = np.nonzero(np.abs(z - 1) > band)[0]
    if not len(outside):
        out["settling_time"] = t[0]
    elif outside[-1] == len(z) - 1:
        out["settling_time"] = np.nan
    else:
        i = outside[-1]
        a, b = abs(z[i] - 1), abs(z[i + 1] - 1)
        out["settling_time"] = t[i] + (a - band) / (a - b) * (t[i + 1] - t[i])
    return out
