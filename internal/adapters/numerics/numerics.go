// Package numerics adapts NumPy, SciPy, SymPy and Maxima for linear algebra,
// differential equations, roots, integrals and symbolic math, and runs user
// scripts in Python, Octave and Julia.
package numerics

import (
	"context"
	_ "embed"
	"time"

	"github.com/apv022/crimson/internal/adapters/pylib"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

const domain = "math"

var (
	//go:embed linear.py
	linearPy string
	//go:embed leastsq.py
	leastsqPy string
	//go:embed eigen.py
	eigenPy string
	//go:embed ode.py
	odePy string
	//go:embed roots.py
	rootsPy string
	//go:embed integrate.py
	integratePy string
)

var scipy = []string{"numpy", "scipy"}
var needScipy = []string{"python:numpy,scipy"}

const matrixDoc = `Rows separated by ; or new lines, entries by spaces or commas: "4 -2; -2 4". Entries may be expressions without spaces, such as 2*k or 1/3. A JSON list of rows works too.`
const exprDoc = "Operators + - * / ^, functions such as sin, exp, log (natural), sqrt, abs, min, max and where(x < 1, a, b), constants pi and e."

func text(title, doc, example string) *schema.Schema {
	return (&schema.Schema{Type: schema.String, Title: title, Format: schema.Multiline}).Doc(doc).With(example)
}

func optional(title, doc string) *schema.Schema {
	return (&schema.Schema{Type: schema.String, Title: title, Format: schema.Multiline}).Doc(doc)
}

func open(title, doc string) *schema.Schema {
	s := schema.Obj().OpenObj().Doc(doc)
	s.Title = title
	return s
}

func constants() schema.Field {
	return schema.F("constants", open("Constants", `Names and values used in the expressions, such as {"k": "2 kN/m", "m": 1.5}. Quantities are converted to SI. Sweep one with constants.k.`))
}

// solver runs a script that takes the shared constants object.
func solver(name, source string, files ...string) func(context.Context, *op.Env) (*op.Result, error) {
	return func(ctx context.Context, env *op.Env) (*op.Result, error) {
		c, err := pylib.Constants(env, "constants")
		if err != nil {
			return nil, err
		}
		return pylib.Job{Name: name, Source: source, Needs: scipy, Files: files, Lib: map[string]string{"linear.py": linearPy},
			Extra: map[string]any{"constants": c}}.Run(ctx, env)
	}
}

func init() {
	aText := func(example string) schema.Field { return schema.F("a", text("Matrix A", matrixDoc, example)) }
	aFile := schema.F("a_file", schema.FilePath("Matrix A from a file", ".csv", ".json", ".txt").Doc("Used instead of the typed matrix. Numbers only, a header row is fine."))
	bFile := schema.F("b_file", schema.FilePath("b from a file", ".csv", ".json", ".txt").Doc("Used instead of the typed values."))
	bCol := schema.F("b_column", schema.Str("Column of b in its file").Doc("Name or number; empty uses every column as a right-hand side."))

	op.Register(op.Func{S: op.Spec{
		ID: "math.linear", Domain: domain, Title: "Linear system", Needs: needScipy,
		Summary: "Solve A x = b for a square matrix and say how far the answer can be trusted.",
		Params: schema.Obj(aText("4 -2 1; -2 4 -2; 1 -2 4"), aFile, schema.F("b", text("Right-hand side b", "One number per row; several columns solve several systems.", "11 -16 17")), bFile, bCol,
			schema.F("method", schema.Pick("Method", "auto", "lu", "cholesky", "qr").Doc("auto uses Cholesky for symmetric positive definite matrices and LU otherwise.")), constants()),
		Metrics: []op.MetricDoc{{Name: "x_1 ...", Description: "solution components (x_1_2 is component 1 for the second right-hand side)"},
			{Name: "condition_number", Description: "2-norm condition number of A"}, {Name: "residual_norm", Description: "2-norm of b - A x"},
			{Name: "relative_residual", Description: "residual norm over the norm of b"}, {Name: "relative_error_bound", Description: "estimated bound on the relative error of x"},
			{Name: "determinant", Description: "determinant of A"}},
		Assumptions: []string{"Dense double precision arithmetic."},
	}, F: solver("linear", linearPy, "a_file", "b_file")})

	op.Register(op.Func{S: op.Spec{
		ID: "math.leastsq", Domain: domain, Title: "Linear least squares", Needs: needScipy,
		Summary: "Best fit x of an overdetermined system A x = b, with rank, residuals and standard errors.",
		Params: schema.Obj(aText("1 0; 1 1; 1 2; 1 3"), aFile, schema.F("b", text("Right-hand side b", "One number per row.", "6 0 0 2")), bFile, bCol,
			schema.F("nonnegative", schema.Bool("Only x of zero or more").With(false)), constants()),
		Metrics: []op.MetricDoc{{Name: "x_1 ...", Description: "solution components"}, {Name: "x_1_se ...", Description: "standard errors"}, {Name: "rank", Description: "numerical rank"},
			{Name: "rms_residual", Description: "root mean square residual"}, {Name: "condition_number", Description: "2-norm condition number of A"}},
	}, F: solver("leastsq", leastsqPy, "a_file", "b_file")})

	op.Register(op.Func{S: op.Spec{
		ID: "math.eigen", Domain: domain, Title: "Eigenvalues", Needs: needScipy,
		Summary: "Eigenvalues and vectors of A, or of A v = lambda B v, for example natural frequencies from stiffness and mass matrices.",
		Params: schema.Obj(aText("2 -1 0; -1 2 -1; 0 -1 2"), aFile, schema.F("b", optional("Matrix B (optional)", "For the generalized problem A v = lambda B v, such as a mass matrix. "+matrixDoc)), bFile,
			schema.F("meaning", schema.Pick("Eigenvalues are", "plain", "omega_squared").Doc("omega_squared reports natural frequencies in Hz (A stiffness, B mass, both in SI).")), constants()),
		Metrics: []op.MetricDoc{{Name: "lambda_1 ...", Description: "eigenvalues by ascending real part"}, {Name: "f_1 ...", Unit: "Hz", Description: "natural frequencies"},
			{Name: "spectral_radius", Description: "largest absolute eigenvalue"}, {Name: "max_residual", Description: "largest relative residual"}, {Name: "complex_count", Description: "eigenvalues with an imaginary part"}},
	}, F: solver("eigen", eigenPy, "a_file", "b_file")})

	op.Register(op.Func{S: op.Spec{
		ID: "math.ode", Domain: domain, Title: "Differential equations", Needs: needScipy,
		Summary: "Initial value problems typed as equations such as x'' = -k/m*x - c/m*x'.",
		Params: schema.Obj(
			schema.F("equations", text("Equations", "One per line: x' = ... or x'' = ... up to the fourth order; t is time. "+exprDoc, "x'' = -k/m*x - c/m*x'")),
			schema.F("initial", open("Initial values", `Such as {"x": "10 mm", "x'": 0}.`).With(map[string]any{"x": 1.0, "x'": 0.0})),
			schema.F("constants", open("Constants", `Such as {"k": "2 kN/m", "m": 1.5}. Quantities are converted to SI. Sweep one with constants.k.`).With(map[string]any{"k": 100.0, "m": 1.0, "c": 0.5})),
			schema.F("start", schema.Qty("Start time", "s").With(0.0)), schema.F("end", schema.Qty("End time", "s").With(10.0)),
			schema.F("outputs", optional("Extra outputs", "One per line: energy = 0.5*m*x'^2 + 0.5*k*x^2")),
			schema.F("stop", schema.Str("Stop when this reaches zero").Doc("Optional expression, such as x - 0.1.")),
			schema.F("units", open("Display units", `Such as {"x": "mm"}; values are computed in SI and shown in these.`)),
			schema.F("method", schema.Pick("Method", "RK45", "DOP853", "RK23", "Radau", "BDF", "LSODA").Doc("Use Radau or BDF for stiff problems.")),
			schema.F("rtol", schema.Num("Relative tolerance").With(1e-8).Range(1e-13, 0.1).Adv()), schema.F("atol", schema.Num("Absolute tolerance").With(1e-10).Range(1e-300, 1).Adv()),
			schema.F("points", schema.Int("Output points").With(1001.0).Range(2, 200000).Adv())),
		Metrics: []op.MetricDoc{{Name: "<state>_end, <state>_max, <state>_min", Description: "for every state and output; x' is called x_dot"}, {Name: "stop_time", Unit: "s", Description: "when the stop expression reached zero"},
			{Name: "tolerance_change", Description: "largest relative change with tolerances 100 times tighter"}, {Name: "evaluations", Description: "right-hand side evaluations"}},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		c, err := pylib.Constants(env, "constants")
		if err != nil {
			return nil, err
		}
		i, err := pylib.Constants(env, "initial")
		if err != nil {
			return nil, err
		}
		u, err := pylib.Scales(env, "units")
		if err != nil {
			return nil, err
		}
		return pylib.Job{Name: "ode", Source: odePy, Needs: scipy, Extra: map[string]any{"constants": c, "initial": i, "units": u}}.Run(ctx, env)
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "math.roots", Domain: domain, Title: "Roots of equations", Needs: needScipy,
		Summary: "Every root of one equation in an interval, or one solution of a nonlinear system from starting values.",
		Params: schema.Obj(
			schema.F("equations", text("Equations", "One per line, as left = right or an expression that should be zero. "+exprDoc, "cos(x) = x")),
			schema.F("from", schema.Num("Search from").With(0.0).Doc("For one unknown without a starting value.")), schema.F("to", schema.Num("Search to").With(10.0)),
			schema.F("guess", open("Starting values", `For a system: {"x": 1, "y": 2}. When given, the interval is not searched.`)), constants()),
		Metrics: []op.MetricDoc{{Name: "x_1 ...", Description: "roots in the interval, named after the unknown"}, {Name: "x, y ...", Description: "solution of a system, named after the unknowns"},
			{Name: "root_count", Description: "roots found in the interval"}, {Name: "max_residual", Description: "largest absolute residual"}},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		c, err := pylib.Constants(env, "constants")
		if err != nil {
			return nil, err
		}
		g, err := pylib.Constants(env, "guess")
		if err != nil {
			return nil, err
		}
		return pylib.Job{Name: "roots", Source: rootsPy, Needs: scipy, Extra: map[string]any{"constants": c, "guess": g}}.Run(ctx, env)
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "math.integrate", Domain: domain, Title: "Definite integral", Needs: needScipy,
		Summary: "Adaptive quadrature over one, two or three variables, with infinite limits allowed.",
		Params: schema.Obj(
			schema.F("integrand", schema.Str("Integrand").Doc(exprDoc).With("exp(-x^2)")),
			schema.F("limits", text("Limits", "One line per variable, outermost first: x = 0 .. 1. Later limits may use earlier variables: y = 0 .. x. inf is infinity.", "x = -inf .. inf")),
			constants(), schema.F("unit", schema.Str("Unit of the result").Doc("Optional; the value is computed in SI and shown in this unit.")),
			schema.F("rtol", schema.Num("Relative tolerance").With(1e-10).Range(1e-13, 0.1).Adv()), schema.F("atol", schema.Num("Absolute tolerance").With(1e-12).Range(0, 1).Adv())),
		Metrics: []op.MetricDoc{{Name: "value", Description: "value of the integral"}, {Name: "error_estimate", Description: "estimated absolute error"}, {Name: "evaluations", Description: "integrand evaluations"}},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		c, err := pylib.Constants(env, "constants")
		if err != nil {
			return nil, err
		}
		extra := map[string]any{"constants": c}
		if u := env.Str("unit"); u != "" {
			s, err := pylib.ScaleOf(u)
			if err != nil {
				return nil, err
			}
			extra["scale"] = s
		}
		return pylib.Job{Name: "integral", Source: integratePy, Needs: scipy, Extra: extra}.Run(ctx, env)
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "math.symbolic", Domain: domain, Title: "Symbolic math", Needs: []string{"python:mpmath,numpy,scipy,sympy"}, Timeout: 5 * time.Minute,
		Summary: "Differentiate, integrate, solve, simplify, expand or factor exactly, with a numerical check of the answer.",
		Params: schema.Obj(
			schema.F("task", schema.Pick("Task", "differentiate", "integrate", "solve", "simplify", "expand", "factor")),
			schema.F("expression", text("Expression", exprDoc+" For solve, write one equation per line.", "x^2*sin(x)")),
			schema.F("variable", schema.Str("Variable").With("x").Doc("For a system, several separated by commas.")),
			schema.F("order", schema.Int("Order of the derivative").With(1.0).Range(1, 20)),
			schema.F("lower", schema.Str("Lower limit").Doc("For a definite integral; inf and -inf work.")), schema.F("upper", schema.Str("Upper limit")),
			schema.F("assume", schema.Pick("Symbols are", "real", "positive", "complex").Doc("With real or positive, solve leaves out solutions that are not.")),
			schema.F("values", open("Values", `Numbers for the symbols, such as {"x": 2}, to evaluate the result.`)),
			schema.F("cross_check", schema.Bool("Also solve with Maxima").With(false).Doc("Solves the problem again with Maxima, if installed, and compares numbers."))),
		Metrics: []op.MetricDoc{{Name: "result", Description: "the exact result as text"}, {Name: "value", Description: "its numerical value when no symbol is left"}, {Name: "solution_count", Description: "solutions found"},
			{Name: "x_1 ...", Description: "numerical solutions, named after the unknown"}, {Name: "check_error", Description: "largest relative difference in the numerical check"}, {Name: "maxima_difference", Description: "largest relative difference from Maxima"}},
	}, F: runSymbolic})
}
