// Package analysis adapts NumPy and SciPy for measured data: tables,
// regression, curve fitting, uncertainty propagation and optimisation.
package analysis

import (
	"context"
	_ "embed"
	"fmt"
	"math"

	"github.com/apv022/crimson/internal/adapters/pylib"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/units"
)

const domain = "analysis"

var (
	//go:embed describe.py
	describePy string
	//go:embed histogram.py
	histogramPy string
	//go:embed fitting.py
	fittingPy string
	//go:embed regression.py
	regressionPy string
	//go:embed fit.py
	fitPy string
	//go:embed uncertainty.py
	uncertaintyPy string
	//go:embed optimise.py
	optimisePy string
)

var scipy = []string{"numpy", "scipy"}

func job(name, source string, extra map[string]any, files ...string) pylib.Job {
	return pylib.Job{Name: name, Source: source, Needs: scipy, Files: files, Extra: extra, Lib: map[string]string{"fitting.py": fittingPy}}
}

func plain(name, source string) func(context.Context, *op.Env) (*op.Result, error) {
	return func(ctx context.Context, env *op.Env) (*op.Result, error) {
		return job(name, source, nil, "file").Run(ctx, env)
	}
}

func table(title string) *schema.Schema {
	return schema.FilePath(title, ".csv", ".json", ".txt", ".tsv").Doc("A table with a header row; units go in brackets, as in time [s]. JSON may be a list of records.")
}

func open(title, doc string) *schema.Schema {
	s := schema.Obj().OpenObj().Doc(doc)
	s.Title = title
	return s
}

func list(title, doc string, fields ...schema.Field) *schema.Schema {
	s := schema.ArrayOf(title, schema.Obj(fields...)).Doc(doc).With([]any{})
	s.MaxItems = 200
	return s
}

const exprDoc = "Operators + - * / ^, functions such as sin, exp, log (natural), sqrt, constants pi and e."

func init() {
	need := []string{"python:numpy,scipy"}
	op.Register(op.Func{S: op.Spec{
		ID: "data.describe", Domain: domain, Title: "Describe a table", Needs: need,
		Summary: "Load a CSV or JSON table and report counts, means, spread, missing values, correlations and plots.",
		Params: schema.Obj(schema.R("file", table("Table")), schema.F("columns", schema.ArrayOf("Columns", schema.Str("Column")).Doc("Names or numbers; empty means every numeric column.")),
			schema.F("x", schema.Str("Plot against").Doc("Column for the horizontal axis; empty uses the row number."))),
		Metrics: []op.MetricDoc{{Name: "rows", Description: "data rows"}, {Name: "columns", Description: "columns"}, {Name: "<column>_mean, _std, _min, _max, _median", Description: "statistics of each numeric column, named in lower case with underscores"},
			{Name: "correlation", Description: "Pearson correlation when two columns are chosen"}},
	}, F: plain("describe", describePy)})

	op.Register(op.Func{S: op.Spec{
		ID: "data.histogram", Domain: domain, Title: "Histogram", Needs: need,
		Summary: "Distribution of one column with a normal curve, a normality test and the standard error of the mean.",
		Params: schema.Obj(schema.R("file", table("Table")), schema.F("column", schema.Str("Column").Doc("Name or number; empty takes the first numeric column.")),
			schema.F("bins", schema.Int("Bins").With(0.0).Range(0, 10000).Doc("0 picks a number.")), schema.F("from", schema.Num("From")), schema.F("to", schema.Num("To"))),
		Metrics: []op.MetricDoc{{Name: "mean", Description: "mean"}, {Name: "std", Description: "sample standard deviation"}, {Name: "standard_error", Description: "standard deviation of the mean"}, {Name: "median", Description: "median"},
			{Name: "normality_p", Description: "p-value of a normality test"}, {Name: "skewness", Description: "sample skewness"}},
	}, F: plain("histogram", histogramPy)})

	fitFields := func(x *schema.Schema) []schema.Field {
		return []schema.Field{schema.R("file", table("Table")), schema.F("x", x), schema.F("y", schema.Str("y column").Doc("Empty takes the first numeric column that is not x."))}
	}
	sigma := []schema.Field{
		schema.F("sigma_column", schema.Str("Column with the uncertainty of y").Doc("Standard uncertainties, in the unit of y.")),
		schema.F("sigma", schema.Num("Uncertainty of y").Doc("The same standard uncertainty for every point, in the unit of y.").Pos()),
		schema.F("absolute", schema.Bool("Take the uncertainties at face value").With(true).Doc("Otherwise they are only weights and the scatter sets the size.")),
		schema.F("confidence", schema.Num("Confidence level in %").With(95.0).Range(1, 99.999)),
	}
	quality := []op.MetricDoc{{Name: "r_squared", Description: "coefficient of determination"}, {Name: "residual_std", Description: "residual standard deviation"}, {Name: "reduced_chi_squared", Description: "chi-squared per degree of freedom, with given uncertainties"}, {Name: "degrees_of_freedom", Description: "points minus parameters"}}
	op.Register(op.Func{S: op.Spec{
		ID: "data.regression", Domain: domain, Title: "Linear regression", Needs: need,
		Summary: "Fit a line, a polynomial or a plane, with standard uncertainties, confidence band and residuals.",
		Params: schema.Obj(append(append(fitFields(schema.ArrayOf("x columns", schema.Str("Column")).Doc("One column, or several for a multiple regression. Empty takes the first numeric column.")),
			schema.F("degree", schema.Int("Polynomial degree").With(1.0).Range(1, 12)), schema.F("intercept", schema.Bool("Fit an intercept").With(true))), sigma...)...),
		Metrics: append([]op.MetricDoc{{Name: "slope, slope_se", Description: "slope and its standard uncertainty (slope_<column> with several x columns)"}, {Name: "intercept, intercept_se", Description: "intercept and its standard uncertainty"},
			{Name: "coefficient_2 ...", Description: "higher polynomial coefficients, each with _se"}}, quality...),
	}, F: plain("regression", regressionPy)})

	op.Register(op.Func{S: op.Spec{
		ID: "data.fit", Domain: domain, Title: "Curve fit", Needs: need,
		Summary: "Fit a nonlinear model you type, such as a*exp(-x/tau) + c, with standard uncertainties and a confidence band.",
		Params: schema.Obj(append(append(fitFields(schema.Str("x column").Doc("Empty takes the first numeric column.")),
			schema.F("model", schema.Str("Model").Doc("A formula in the variable; every other name is a parameter to fit. "+exprDoc).With("a*exp(-x/tau) + c")),
			schema.F("variable", schema.Str("Variable").With("x")),
			schema.F("parameters", list("Starting values and bounds", "Optional but recommended: a poor start can end in the wrong place.", schema.R("name", schema.Str("Parameter")), schema.F("start", schema.Num("Start")), schema.F("min", schema.Num("Minimum")), schema.F("max", schema.Num("Maximum")))),
			schema.F("units", open("Units of the parameters", `Labels for the results, such as {"tau": "s"}.`)),
			schema.F("constants", open("Constants", "Names in the model that are not fitted, in the units of the file.")),
			schema.F("restarts", schema.Int("Extra starting points").With(0.0).Range(0, 1000).Doc("0 tries 60 when a starting value is missing and none otherwise.").Adv())), sigma...)...),
		Metrics: append([]op.MetricDoc{{Name: "<parameter>, <parameter>_se", Description: "each parameter and its standard uncertainty"}}, quality...),
	}, F: runFit})

	op.Register(op.Func{S: op.Spec{
		ID: "data.uncertainty", Domain: domain, Title: "Uncertainty propagation", Needs: need,
		Summary: "Combine measurement uncertainties through a formula with units, by the GUM formula and by Monte Carlo.",
		Params: schema.Obj(
			schema.F("expression", schema.Str("Formula").Doc(exprDoc).With("P = V^2/R")),
			schema.F("quantities", list("Quantities", "Each with its value and uncertainty in any unit.", schema.R("name", schema.Str("Name")), schema.R("value", &schema.Schema{Type: schema.Any, Title: "Value", Description: `Such as "12.05 V".`}),
				schema.F("uncertainty", &schema.Schema{Type: schema.Any, Title: "Uncertainty", Description: `Such as "50 mV" or "1 %" of the value; a plain number is in the unit of the value.`}),
				schema.F("distribution", schema.Pick("Uncertainty is", "standard", "expanded", "uniform", "triangular").Doc("standard: one standard deviation. expanded: k times that. uniform or triangular: half the width of the range.")),
				schema.F("k", schema.Num("Coverage factor k").With(2.0).Pos().Doc("For an expanded uncertainty.")), schema.F("dof", schema.Num("Degrees of freedom").With(0.0).AtLeast(0).Doc("0 means infinitely many."))).
				With([]any{map[string]any{"name": "V", "value": "12 V", "uncertainty": "50 mV"}, map[string]any{"name": "R", "value": "100 ohm", "uncertainty": "1 %", "distribution": "uniform"}})),
			schema.F("unit", schema.Str("Unit of the result").Doc("Empty shows the SI unit.")),
			schema.F("correlations", list("Correlations", "Between pairs of quantities.", schema.R("a", schema.Str("Quantity")), schema.R("b", schema.Str("Quantity")), schema.R("r", schema.Num("Correlation").Range(-1, 1)))),
			schema.F("confidence", schema.Num("Coverage in %").With(95.0).Range(1, 99.999)),
			schema.F("samples", schema.Int("Monte Carlo samples").With(200000.0).Range(0, 5e6)), schema.F("seed", schema.Int("Random seed").With(1.0).Range(0, 1<<31).Adv())),
		Metrics: []op.MetricDoc{{Name: "value", Description: "the result"}, {Name: "standard_uncertainty", Description: "combined standard uncertainty"}, {Name: "expanded_uncertainty", Description: "for the chosen coverage"}, {Name: "mc_standard_uncertainty", Description: "from Monte Carlo"},
			{Name: "mc_low, mc_high", Description: "Monte Carlo coverage interval"}, {Name: "gum_valid", Description: "1 when both methods agree to two digits"}, {Name: "largest_contributor", Description: "quantity that matters most"}},
	}, F: runUncertainty})

	op.Register(op.Func{S: op.Spec{
		ID: "data.optimise", Domain: domain, Title: "Optimise a formula", Needs: need,
		Summary: "Minimise or maximise a formula within ranges and constraints.",
		Params: schema.Obj(
			schema.F("objective", schema.Str("Objective").Doc(exprDoc).With("(1 - x)^2 + 100*(y - x^2)^2")), schema.F("goal", schema.Pick("Goal", "minimise", "maximise")),
			schema.F("variables", list("Variables", "Each with the range to search; quantities are converted to SI.", schema.R("name", schema.Str("Name")), schema.R("min", &schema.Schema{Type: schema.Any, Title: "From"}), schema.R("max", &schema.Schema{Type: schema.Any, Title: "To"})).
				With([]any{map[string]any{"name": "x", "min": -2.0, "max": 2.0}, map[string]any{"name": "y", "min": -1.0, "max": 3.0}})),
			schema.F("constraints", (&schema.Schema{Type: schema.String, Title: "Constraints", Format: schema.Multiline}).Doc("One per line: left <= right, left >= right or left = right.")),
			schema.F("constants", open("Constants", `Such as {"F": "2 kN"}; quantities are converted to SI.`)),
			schema.F("units", open("Display units", `Such as {"d": "mm", "objective": "kg"}.`)),
			schema.F("starts", schema.Int("Local searches").With(12.0).Range(1, 500).Adv()), schema.F("seed", schema.Int("Random seed").With(1.0).Range(0, 1<<31).Adv())),
		Metrics: []op.MetricDoc{{Name: "objective", Description: "best value"}, {Name: "<variable>", Description: "each variable at the optimum"}, {Name: "max_violation", Description: "largest relative constraint violation"}, {Name: "agreeing_starts", Description: "local searches that found the same value"}},
	}, F: runOptimise})
}

func runFit(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := pylib.Constants(env, "constants")
	if err != nil {
		return nil, err
	}
	u, err := pylib.Scales(env, "units")
	if err != nil {
		return nil, err
	}
	return job("curvefit", fitPy, map[string]any{"constants": c, "units": u}, "file").Run(ctx, env)
}

type quantity struct {
	Name         string  `json:"name"`
	Value        float64 `json:"value"` // SI
	U            float64 `json:"u"`     // standard uncertainty, SI
	Dof          float64 `json:"dof"`
	Distribution string  `json:"distribution"` // normal, uniform or triangular
	Dim          []int   `json:"dim"`
	Unit         string  `json:"unit"`
	Factor       float64 `json:"factor"`
	Text         string  `json:"text"`
}

func runUncertainty(ctx context.Context, env *op.Env) (*op.Result, error) {
	raw, _ := env.Params["quantities"].([]any)
	var qs []quantity
	for _, r := range raw {
		m, _ := r.(map[string]any)
		q, err := parseQuantity(m)
		if err != nil {
			return nil, err
		}
		qs = append(qs, q)
	}
	if len(qs) == 0 {
		return nil, fmt.Errorf("give at least one quantity")
	}
	extra := map[string]any{"resolved": qs}
	if u := env.Str("unit"); u != "" {
		s, err := pylib.ScaleOf(u)
		if err != nil {
			return nil, err
		}
		extra["scale"] = s
	}
	return job("propagate", uncertaintyPy, extra).Run(ctx, env)
}

func parseQuantity(m map[string]any) (quantity, error) {
	name, _ := m["name"].(string)
	fail := func(err error) (quantity, error) { return quantity{}, fmt.Errorf("%s: %w", name, err) }
	v, u, err := pylib.SI(m["value"])
	if err != nil {
		return fail(err)
	}
	q := quantity{Name: name, Value: v, Unit: u.Symbol, Factor: u.Factor, Distribution: "normal", Text: fmt.Sprintf("%.6g", u.FromSI(v))}
	for _, e := range u.Dim {
		q.Dim = append(q.Dim, int(e))
	}
	q.Dof, _ = m["dof"].(float64)
	switch x := m["uncertainty"].(type) {
	case nil:
	case float64:
		q.U = x * u.Factor
	case string:
		d, err := units.Split(x)
		if err != nil {
			return fail(err)
		}
		du, err := units.ParseUnit(d.Unit)
		switch {
		case err != nil:
			return fail(err)
		case d.Unit == "%" && u.Symbol != "%":
			if u.Offset != 0 {
				return fail(fmt.Errorf("a percentage of a temperature in %s is ambiguous; give the uncertainty in K", u.Symbol))
			}
			q.U = math.Abs(v) * d.Value / 100
		case d.Unit == "":
			q.U = d.Value * u.Factor
		case !du.Compatible(u):
			return fail(fmt.Errorf("the uncertainty is in %s but the value is in %s", d.Unit, u.Symbol))
		default: // a difference, so offsets such as degC do not count
			q.U = d.Value * du.Factor
		}
	default:
		return fail(fmt.Errorf("the uncertainty must be a number or text such as \"50 mV\""))
	}
	if !(q.U >= 0) || math.IsInf(q.U, 0) {
		return fail(fmt.Errorf("the uncertainty must be zero or more"))
	}
	switch m["distribution"] {
	case "expanded":
		k, _ := m["k"].(float64)
		if !(k > 0) {
			k = 2
		}
		q.U /= k
	case "uniform":
		q.U, q.Distribution = q.U/math.Sqrt(3), "uniform"
	case "triangular":
		q.U, q.Distribution = q.U/math.Sqrt(6), "triangular"
	}
	return q, nil
}

func runOptimise(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := pylib.Constants(env, "constants")
	if err != nil {
		return nil, err
	}
	u, err := pylib.Scales(env, "units")
	if err != nil {
		return nil, err
	}
	raw, _ := env.Params["variables"].([]any)
	vars := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, _ := r.(map[string]any)
		name, _ := m["name"].(string)
		lo, lu, err := pylib.SI(m["min"])
		if err != nil {
			return nil, fmt.Errorf("%s: from: %w", name, err)
		}
		hi, hu, err := pylib.SI(m["max"])
		if err != nil {
			return nil, fmt.Errorf("%s: to: %w", name, err)
		}
		if !lu.Compatible(hu) {
			return nil, fmt.Errorf("%s: the two ends of the range have different units", name)
		}
		if _, ok := u[name]; !ok && lu.Symbol != "" { // show it the way it was typed
			if u[name], err = pylib.ScaleOf(lu.Symbol); err != nil {
				return nil, err
			}
		}
		vars = append(vars, map[string]any{"name": name, "min": lo, "max": hi})
	}
	return job("optimise", optimisePy, map[string]any{"constants": c, "units": u, "variables": vars}).Run(ctx, env)
}
