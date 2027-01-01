"""Safe math expressions for Crimson.

Text such as "a*exp(-x/tau) + b" is parsed with Python's ast module and then
checked against an allowlist: numbers, declared names, arithmetic, a fixed set
of functions and, inside where(), comparisons. Nothing is ever passed to eval,
exec or SymPy's parse_expr, so an expression cannot run code.
"""
import ast
import math
from fractions import Fraction

MAX_LEN = 4000
MAX_NODES = 2000
MAX_DEPTH = 80

CONSTANTS = {"pi": math.pi, "e": math.e}
# name: (fewest, most) arguments
FUNCTIONS = {
    "sin": (1, 1), "cos": (1, 1), "tan": (1, 1), "asin": (1, 1), "acos": (1, 1), "atan": (1, 1), "atan2": (2, 2),
    "sinh": (1, 1), "cosh": (1, 1), "tanh": (1, 1), "asinh": (1, 1), "acosh": (1, 1), "atanh": (1, 1),
    "exp": (1, 1), "log": (1, 1), "ln": (1, 1), "log10": (1, 1), "log2": (1, 1), "sqrt": (1, 1), "cbrt": (1, 1),
    "abs": (1, 1), "sign": (1, 1), "floor": (1, 1), "ceil": (1, 1), "min": (2, 20), "max": (2, 20),
    "erf": (1, 1), "erfc": (1, 1), "gamma": (1, 1), "factorial": (1, 1), "step": (1, 1), "where": (3, 3),
}
BINOPS = (ast.Add, ast.Sub, ast.Mult, ast.Div, ast.Pow)
COMPARE = (ast.Lt, ast.LtE, ast.Gt, ast.GtE)


class ExprError(ValueError):
    """The text is not an expression Crimson accepts."""


def check_name(name):
    """Refuse names that cannot be used as a variable."""
    import keyword
    if not name.isidentifier() or len(name) > 40 or name.startswith("__") or keyword.iskeyword(name):
        raise ExprError(f"{name!r} cannot be used as a name; use letters, digits and _ (and not a reserved word)")
    if name in FUNCTIONS:
        raise ExprError(f"{name!r} is the name of a function; pick another name")
    return name


def parse(text, names=None, inf=False):
    """Parse text and return its checked syntax tree.

    names lists the allowed variables; None allows any and reports them
    through free_names. inf also accepts the name "inf".
    """
    text = str(text).strip()
    if not text:
        raise ExprError("the expression is empty")
    if len(text) > MAX_LEN:
        raise ExprError(f"the expression is longer than {MAX_LEN} characters")
    src = " ".join(text.replace("^", "**").replace("\u2212", "-").replace("\u00b7", "*").replace("\u00d7", "*").split())
    try:
        tree = ast.parse(src, mode="eval").body
    except (SyntaxError, ValueError, RecursionError, MemoryError) as err:
        why = getattr(err, "msg", None) or "cannot be read"
        raise ExprError(f"{shorten(text)!r}: {why} (write products with *, as in 2*x)") from None
    count = [0]

    def walk(node, depth, in_where=False):
        count[0] += 1
        if count[0] > MAX_NODES or depth > MAX_DEPTH:
            raise ExprError("the expression is too large")
        if isinstance(node, ast.BinOp) and isinstance(node.op, BINOPS):
            walk(node.left, depth + 1)
            walk(node.right, depth + 1)
        elif isinstance(node, ast.UnaryOp) and isinstance(node.op, (ast.UAdd, ast.USub)):
            walk(node.operand, depth + 1)
        elif isinstance(node, ast.Constant) and type(node.value) in (int, float):
            try:
                ok = math.isfinite(float(node.value))
            except OverflowError:
                ok = False
            if not ok:
                raise ExprError("a number in the expression is too large")
        elif isinstance(node, ast.Name):
            if node.id in FUNCTIONS:
                raise ExprError(f"{node.id} is a function and needs parentheses")
            if names is not None and node.id not in names and node.id not in CONSTANTS and not (inf and node.id == "inf"):
                known = ", ".join(sorted(names)) or "none"
                raise ExprError(f"unknown name {node.id!r} (known: {known})")
            if names is None and node.id not in CONSTANTS:
                check_name(node.id)
        elif isinstance(node, ast.Call):
            if not isinstance(node.func, ast.Name) or node.func.id not in FUNCTIONS:
                what = node.func.id if isinstance(node.func, ast.Name) else "that"
                raise ExprError(f"{what!r} is not an available function (available: {', '.join(sorted(FUNCTIONS))}); write products with *")
            lo, hi = FUNCTIONS[node.func.id]
            if node.keywords or not lo <= len(node.args) <= hi:
                raise ExprError(f"{node.func.id} takes {lo if lo == hi else f'{lo} to {hi}'} argument(s)")
            for i, arg in enumerate(node.args):
                walk(arg, depth + 1, node.func.id == "where" and i == 0)
        elif in_where and isinstance(node, ast.Compare) and len(node.ops) == 1 and isinstance(node.ops[0], COMPARE):
            walk(node.left, depth + 1)
            walk(node.comparators[0], depth + 1)
        elif in_where and isinstance(node, ast.BoolOp):
            for v in node.values:
                walk(v, depth + 1, True)
        else:
            raise ExprError(f"{shorten(text)!r}: only numbers, names, + - * / ^, parentheses and the listed functions are allowed (found {type(node).__name__})")

    walk(tree, 0)
    # where() needs a condition, and a condition is only meaningful there.
    for node in ast.walk(tree):
        if isinstance(node, ast.Call) and node.func.id == "where" and not isinstance(node.args[0], (ast.Compare, ast.BoolOp)):
            raise ExprError("the first argument of where must be a comparison, as in where(x < 1, a, b)")
        if isinstance(node, ast.BoolOp) and not all(isinstance(v, (ast.Compare, ast.BoolOp)) for v in node.values):
            raise ExprError("'and' and 'or' join comparisons only")
    return tree


def shorten(text, n=80):
    return text if len(text) <= n else text[:n - 3] + "..."


def free_names(tree):
    """Variables of a tree, sorted, leaving out constants and functions."""
    funcs = {id(n.func) for n in ast.walk(tree) if isinstance(n, ast.Call)}
    return sorted({n.id for n in ast.walk(tree) if isinstance(n, ast.Name) and id(n) not in funcs and n.id not in CONSTANTS})


def names_in(tree):
    """Like free_names but keeping pi and e, which a variable may shadow."""
    funcs = {id(n.func) for n in ast.walk(tree) if isinstance(n, ast.Call)}
    return {n.id for n in ast.walk(tree) if isinstance(n, ast.Name) and id(n) not in funcs}


def split_equation(line):
    """"left = right" as two texts, or (text, None) without an equals sign."""
    if line.count("=") - 2 * line.count("==") > 1 or "==" in line:
        raise ExprError(f"{shorten(line)!r}: use one = per equation")
    left, eq, right = line.partition("=")
    return (left.strip(), right.strip()) if eq else (line.strip(), None)


def lines_of(text):
    """Non-empty lines without # comments; ; also separates."""
    out = []
    for raw in str(text or "").replace(";", "\n").splitlines():
        line = raw.split("#", 1)[0].strip()
        if line:
            out.append(line)
    if len(out) > 500:
        raise ExprError("too many lines")
    return out


# --- numbers -------------------------------------------------------------

def compile_np(tree):
    """Turn a checked tree into fn(env) that evaluates with NumPy."""
    import numpy as np
    from scipy import special
    np.seterr(all="ignore")
    one = {
        "sin": np.sin, "cos": np.cos, "tan": np.tan, "asin": np.arcsin, "acos": np.arccos, "atan": np.arctan,
        "sinh": np.sinh, "cosh": np.cosh, "tanh": np.tanh, "asinh": np.arcsinh, "acosh": np.arccosh, "atanh": np.arctanh,
        "exp": np.exp, "log": np.log, "ln": np.log, "log10": np.log10, "log2": np.log2, "sqrt": np.sqrt, "cbrt": np.cbrt,
        "abs": np.abs, "sign": np.sign, "floor": np.floor, "ceil": np.ceil, "erf": special.erf, "erfc": special.erfc,
        "gamma": special.gamma, "factorial": lambda x: special.gamma(np.add(x, 1.0)), "step": lambda x: np.heaviside(x, 1.0),
    }
    binary = {ast.Add: np.add, ast.Sub: np.subtract, ast.Mult: np.multiply, ast.Div: np.true_divide, ast.Pow: np.power}
    compare = {ast.Lt: np.less, ast.LtE: np.less_equal, ast.Gt: np.greater, ast.GtE: np.greater_equal}

    def build(node):
        if isinstance(node, ast.Constant):
            v = np.float64(node.value)
            return lambda env: v
        if isinstance(node, ast.Name):
            name = node.id
            default = CONSTANTS.get(name, math.inf if name == "inf" else None)
            if default is None:
                return lambda env: env[name]
            d = np.float64(default)
            return lambda env: env.get(name, d)
        if isinstance(node, ast.UnaryOp):
            f = build(node.operand)
            return (lambda env: np.negative(f(env))) if isinstance(node.op, ast.USub) else f
        if isinstance(node, ast.BinOp):
            op, a, b = binary[type(node.op)], build(node.left), build(node.right)
            return lambda env: op(a(env), b(env))
        if isinstance(node, ast.Compare):
            op, a, b = compare[type(node.ops[0])], build(node.left), build(node.comparators[0])
            return lambda env: op(a(env), b(env))
        if isinstance(node, ast.BoolOp):
            parts = [build(v) for v in node.values]
            join = np.logical_and if isinstance(node.op, ast.And) else np.logical_or
            return lambda env: join.reduce(np.broadcast_arrays(*[p(env) for p in parts]))
        name, args = node.func.id, [build(a) for a in node.args]
        if name in one:
            f, a = one[name], args[0]
            return lambda env: f(a(env))
        if name == "atan2":
            return lambda env: np.arctan2(args[0](env), args[1](env))
        if name == "where":
            return lambda env: np.where(args[0](env), args[1](env), args[2](env))[()]
        pick = np.minimum if name == "min" else np.maximum

        def fold(env):
            v = args[0](env)
            for a in args[1:]:
                v = pick(v, a(env))
            return v
        return fold

    return build(tree)


class Function:
    """A parsed expression ready to evaluate: f(x=1.0, y=array)."""

    def __init__(self, text, names=None, inf=False):
        self.text = str(text).strip()
        self.tree = parse(text, names, inf)
        self.names = free_names(self.tree)
        self._fn = compile_np(self.tree)

    def __call__(self, env):
        return self._fn(env)


def number(text, env=None):
    """Evaluate a constant such as "1/3" or "2*pi*f" with known values."""
    if isinstance(text, (int, float)) and not isinstance(text, bool):
        return float(text)
    env = env or {}
    v = float(Function(text, set(env), inf=True)(env))
    if math.isnan(v):
        raise ExprError(f"{shorten(str(text))!r} is not a number")
    return v


def matrix(text, env=None, what="matrix"):
    """Read "4 -2; -2 4" (rows by ; or line, columns by space or comma) or a
    JSON list of rows. Entries may be expressions without spaces."""
    import json
    import numpy as np
    text = str(text).strip()
    if text.startswith("[["):
        try:
            rows = json.loads(text)
        except ValueError:
            rows = None
        if rows is not None:
            cells = [r if isinstance(r, list) else [r] for r in rows]
        else:
            cells = None
    else:
        cells = None
    if cells is None:
        body = text[1:-1] if text.startswith("[") and text.endswith("]") else text
        cells = [line.replace(",", " ").split() for line in lines_of(body)]
    if not cells or not cells[0]:
        raise ExprError(f"{what} is empty")
    if any(len(r) != len(cells[0]) for r in cells):
        sizes = ", ".join(str(len(r)) for r in cells[:10])
        raise ExprError(f"{what}: every row needs the same number of columns (found {sizes})")
    if len(cells) * len(cells[0]) > 250_000:
        raise ExprError(f"{what} is too large to type in; use a CSV file")
    out = np.empty((len(cells), len(cells[0])))
    for i, row in enumerate(cells):
        for j, cell in enumerate(row):
            try:
                out[i, j] = float(cell)
            except (TypeError, ValueError):
                if not isinstance(cell, str):
                    raise ExprError(f"{what}: row {i + 1}, column {j + 1} is not a number") from None
                out[i, j] = number(cell, env)
    if not np.all(np.isfinite(out)):
        raise ExprError(f"{what} has an entry that is not finite")
    return out


# --- SymPy ---------------------------------------------------------------

def to_sympy(tree, symbols):
    """Build a SymPy expression from a checked tree, without parsing text."""
    import sympy as sp
    funcs = {
        "sin": sp.sin, "cos": sp.cos, "tan": sp.tan, "asin": sp.asin, "acos": sp.acos, "atan": sp.atan, "atan2": sp.atan2,
        "sinh": sp.sinh, "cosh": sp.cosh, "tanh": sp.tanh, "asinh": sp.asinh, "acosh": sp.acosh, "atanh": sp.atanh,
        "exp": sp.exp, "log": sp.log, "ln": sp.log, "log10": lambda x: sp.log(x) / sp.log(10), "log2": lambda x: sp.log(x) / sp.log(2),
        "sqrt": sp.sqrt, "cbrt": sp.cbrt, "abs": sp.Abs, "sign": sp.sign, "floor": sp.floor, "ceil": sp.ceiling,
        "min": sp.Min, "max": sp.Max, "erf": sp.erf, "erfc": sp.erfc, "gamma": sp.gamma, "factorial": sp.factorial,
        "step": lambda x: sp.Heaviside(x, 1),
    }
    rel = {ast.Lt: sp.StrictLessThan, ast.LtE: sp.LessThan, ast.Gt: sp.StrictGreaterThan, ast.GtE: sp.GreaterThan}

    def build(node):
        if isinstance(node, ast.Constant):
            return sp.Integer(node.value) if isinstance(node.value, int) else sp.Rational(repr(node.value))
        if isinstance(node, ast.Name):
            if node.id in symbols:
                return symbols[node.id]
            return {"pi": sp.pi, "e": sp.E, "inf": sp.oo}[node.id]
        if isinstance(node, ast.UnaryOp):
            v = build(node.operand)
            return -v if isinstance(node.op, ast.USub) else v
        if isinstance(node, ast.Compare):
            return rel[type(node.ops[0])](build(node.left), build(node.comparators[0]))
        if isinstance(node, ast.BoolOp):
            return (sp.And if isinstance(node.op, ast.And) else sp.Or)(*[build(v) for v in node.values])
        if isinstance(node, ast.BinOp):
            a, b = build(node.left), build(node.right)
            if isinstance(node.op, ast.Add):
                return a + b
            if isinstance(node.op, ast.Sub):
                return a - b
            if isinstance(node.op, ast.Mult):
                return a * b
            if isinstance(node.op, ast.Div):
                if b == 0:
                    raise ExprError("the expression divides by zero")
                return a / b
            if b.is_number and abs(float(sp.re(b.evalf(15)))) > 1000:
                raise ExprError("exponents above 1000 are not supported in exact arithmetic")
            return a ** b
        args = [build(a) for a in node.args]
        name = node.func.id
        if name in ("factorial", "gamma") and args[0].is_number and abs(float(args[0].evalf(15))) > 1000:
            raise ExprError(f"{name} of a number above 1000 is not supported in exact arithmetic")
        if name == "where":
            return sp.Piecewise((args[1], args[0]), (args[2], True))
        return funcs[name](*args)

    return build(tree)


# --- Maxima --------------------------------------------------------------

def to_maxima(tree, names):
    """Write a checked tree in Maxima syntax. names maps variables to safe
    Maxima identifiers, so no text of the user's reaches Maxima."""
    funcs = {"ln": "log", "ceil": "ceiling", "sign": "signum", "factorial": "factorial"}
    unsupported = {"where", "step", "cbrt", "erfc"}
    ops = {ast.Add: "+", ast.Sub: "-", ast.Mult: "*", ast.Div: "/", ast.Pow: "^"}

    def build(node):
        if isinstance(node, ast.Constant):
            f = Fraction(node.value) if isinstance(node.value, int) else Fraction(repr(node.value))
            return f"({f.numerator}/{f.denominator})"
        if isinstance(node, ast.Name):
            if node.id in names:
                return names[node.id]
            return {"pi": "%pi", "e": "%e", "inf": "inf"}[node.id]
        if isinstance(node, ast.UnaryOp):
            return ("(-" if isinstance(node.op, ast.USub) else "(") + build(node.operand) + ")"
        if isinstance(node, ast.BinOp):
            return "(" + build(node.left) + ops[type(node.op)] + build(node.right) + ")"
        if not isinstance(node, ast.Call) or node.func.id in unsupported:
            raise ExprError("this expression uses something the Maxima cross-check does not cover")
        args = [build(a) for a in node.args]
        name = node.func.id
        if name in ("log10", "log2"):
            return f"(log({args[0]})/log({name[3:]}))"
        return funcs.get(name, name) + "(" + ",".join(args) + ")"

    return build(tree)


# --- dimensions ----------------------------------------------------------

# One exponent per base dimension, in the order of units.Dim in Go.
BASE = ("m", "kg", "s", "A", "K", "mol", "cd", "rad", "dB")
ANGLE = 7
NODIM = (Fraction(0),) * len(BASE)


def dim_text(d):
    num = "*".join(BASE[i] + ("" if p == 1 else f"^{p}") for i, p in enumerate(d) if p > 0)
    den = "".join("/" + BASE[i] + ("" if p == -1 else f"^{-p}") for i, p in enumerate(d) if p < 0)
    return (num or "1") + den


def dimension(tree, dims, notes=None):
    """Dimension of a tree given each variable's exponents; raises when terms
    do not match. An angle counts as dimensionless but leaves a note."""
    notes = notes if notes is not None else []
    trig = {"sin", "cos", "tan"}
    keep = {"abs", "floor", "ceil"}

    def plain(d):
        """d without the angle, which counts as dimensionless."""
        return d[:ANGLE] + d[ANGLE + 1:]

    def same(a, b, what):
        if plain(a) != plain(b):
            raise ExprError(f"units do not match: {what} {dim_text(a)} and {dim_text(b)}")
        return a if a[ANGLE] == b[ANGLE] else a[:ANGLE] + (Fraction(0),) + a[ANGLE + 1:]

    def build(node):
        if isinstance(node, ast.Constant):
            return NODIM
        if isinstance(node, ast.Name):
            return dims.get(node.id, NODIM)
        if isinstance(node, ast.UnaryOp):
            return build(node.operand)
        if isinstance(node, ast.Compare):
            return same(build(node.left), build(node.comparators[0]), "compares")
        if isinstance(node, ast.BoolOp):
            for v in node.values:
                build(v)
            return NODIM
        if isinstance(node, ast.BinOp):
            a = build(node.left)
            if isinstance(node.op, ast.Pow):
                b = build(node.right)
                if plain(b) != plain(NODIM):
                    raise ExprError(f"an exponent must be a plain number, not {dim_text(b)}")
                if a == NODIM:
                    return NODIM
                if free_names(node.right) or names_in(node.right):
                    raise ExprError("a quantity with a unit can only be raised to a constant number")
                p = Fraction(float(compile_np(node.right)({}))).limit_denominator(1000)
                return tuple(x * p for x in a)
            b = build(node.right)
            if isinstance(node.op, ast.Mult):
                return tuple(x + y for x, y in zip(a, b))
            if isinstance(node.op, ast.Div):
                return tuple(x - y for x, y in zip(a, b))
            return same(a, b, "adds" if isinstance(node.op, ast.Add) else "subtracts")
        name, args = node.func.id, [build(a) for a in node.args]
        if name == "where":
            return same(args[1], args[2], "chooses between")
        if name in ("min", "max"):
            d = args[0]
            for a in args[1:]:
                d = same(d, a, "compares")
            return d
        if name == "atan2":
            same(args[0], args[1], "atan2 of")
            return NODIM
        if name in keep:
            return args[0]
        if name in ("sign", "step"):
            return NODIM
        if name in ("sqrt", "cbrt"):
            return tuple(x / (2 if name == "sqrt" else 3) for x in args[0])
        if plain(args[0]) != plain(NODIM):
            raise ExprError(f"{name} needs a plain number, not {dim_text(args[0])}")
        if args[0][ANGLE] != 0 and name not in trig:
            notes.append(f"{name} was given an angle and used it in radians")
        return NODIM

    return build(tree)
