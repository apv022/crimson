package analysis

import (
	"math"
	"strings"
	"testing"

	. "github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/units"
)

// NIST Statistical Reference Datasets, linear regression, "Norris" (y then x).
const norris = `y,x
0.1,0.2
338.8,337.4
118.1,118.2
888.0,884.6
9.2,10.1
228.1,226.5
668.5,666.3
998.5,996.3
449.1,448.6
778.9,777.0
559.2,558.2
0.3,0.4
0.1,0.6
778.1,775.5
668.8,666.9
339.3,338.0
448.9,447.5
10.8,11.6
557.7,556.0
228.3,228.1
998.0,995.8
888.8,887.6
119.6,120.2
0.3,0.3
0.6,0.3
557.6,556.8
339.3,339.1
888.0,887.2
998.5,999.0
778.9,779.0
10.2,11.1
117.6,118.3
228.9,229.2
668.4,669.1
449.2,448.9
0.2,0.5
`

// NIST Statistical Reference Datasets, nonlinear regression, "Misra1a".
const misra1a = `volume,pressure
10.07,77.6
14.73,114.9
17.94,141.1
23.93,190.8
29.61,239.9
35.18,289.0
40.02,332.8
44.82,378.4
50.76,434.8
55.05,477.3
61.01,536.8
66.40,593.1
75.47,689.1
81.78,760.0
`

func TestRegressionNorris(t *testing.T) {
	b := New(t).File("data/norris.csv", norris)
	r := b.Run("data.regression", P{"file": "data/norris.csv", "x": []any{"x"}, "y": "y"})
	b.Near(r, "intercept", -0.262323073774029, 1e-11, "")
	b.Near(r, "intercept_se", 0.232818234301152, 1e-11, "")
	b.Near(r, "slope", 1.00211681802045, 1e-13, "")
	b.Near(r, "slope_se", 0.429796848199937e-3, 1e-14, "")
	b.Near(r, "residual_std", 0.884796396144373, 1e-11, "")
	b.Near(r, "r_squared", 0.999993745883712, 1e-13, "")
	b.View(r, "plot", "Data and fitted line")
	b.View(r, "plot", "Residuals")
}

func TestRegressionForms(t *testing.T) {
	b := New(t).File("d.csv", "speed [m/s];force [N];s [N]\n0;1;0.1\n1;3.1;0.1\n2;8.9;0.2\n3;19;0.2\n4;33.1;0.3\n")
	r := b.Run("data.regression", P{"file": "d.csv", "degree": 2, "sigma_column": "s"})
	for name, unit := range map[string]string{"slope": "N*s/m", "coefficient_2": "N*s^2/m^2"} {
		got, err := units.ParseUnit(r.Metrics[name].Unit)
		if want := units.MustUnit(unit); err != nil || got.Dim != want.Dim {
			t.Errorf("%s has the unit %q", name, r.Metrics[name].Unit)
		}
	}
	// Given uncertainties: the standard error of a mean of n equal ones is s/sqrt(n).
	b.File("e.csv", "x,y\n-1,1\n0,2\n1,3.5\n")
	r = b.Run("data.regression", P{"file": "e.csv", "sigma": 0.3})
	b.Near(r, "intercept_se", 0.3/math.Sqrt(3), 1e-14, "")
	b.Near(r, "slope_se", 0.3/math.Sqrt(2), 1e-14, "")
	b.Near(r, "slope", 1.25, 1e-14, "")
	// A plane z = 1 + 2 a - 3 b, exactly.
	b.File("p.json", `[{"a":0,"b":0,"z":1},{"a":1,"b":0,"z":3},{"a":0,"b":1,"z":-2},{"a":2,"b":3,"z":-4}]`)
	r = b.Run("data.regression", P{"file": "p.json", "x": []any{"a", "b"}, "y": "z"})
	b.Near(r, "slope_b", -3, 1e-13, "")
	b.File("c.csv", "x,y\n1,1\n1,2\n1,3\n")
	b.Fail("data.regression", P{"file": "c.csv"}, "linearly dependent")
	b.Fail("data.regression", P{"file": "c.csv", "y": "nope"}, "there is no y column 'nope'")
}

func TestFitMisra(t *testing.T) {
	b := New(t).File("m.csv", misra1a)
	for _, start := range []any{[]any{P{"name": "b1", "start": 500.0}, P{"name": "b2", "start": 0.0001}}, []any{}} { // NIST start 1, and none
		r := b.Run("data.fit", P{"file": "m.csv", "x": "pressure", "y": "volume", "model": "b1*(1 - exp(-b2*x))", "parameters": start})
		b.Near(r, "b1", 2.3894212918e2, 1e-6, "")
		b.Near(r, "b1_se", 2.7070075241, 1e-6, "")
		b.Near(r, "b2", 5.5015643181e-4, 1e-12, "")
		b.Near(r, "b2_se", 7.2668688436e-6, 1e-11, "")
		b.Near(r, "residual_std", 1.0187876330e-1, 1e-9, "")
	}
	b.Fail("data.fit", P{"file": "m.csv", "x": "pressure", "y": "volume", "model": "a*b*x"}, "do not determine all parameters")
	b.Fail("data.fit", P{"file": "m.csv", "model": "__import__('os').getcwd()*x"}, "not an available function")
}

func TestDescribeAndHistogram(t *testing.T) {
	b := New(t).File("d.csv", "# logger 3\nt [s],temp (degC),note\n0,20,a\n1,22,b\n2,,c\n3,24,d\n")
	r := b.Run("data.describe", P{"file": "d.csv"})
	b.Near(r, "rows", 4, 0, "")
	b.Near(r, "numeric_columns", 2, 0, "")
	b.Near(r, "t_mean", 1.5, 0, "s")
	b.Near(r, "temp_mean", 22, 1e-14, "degC")
	b.Near(r, "temp_std", 2, 1e-14, "degC")
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "1 value(s) are missing") {
		t.Errorf("warnings %v", r.Warnings)
	}
	b.File("n.csv", norris)
	r = b.Run("data.histogram", P{"file": "n.csv", "column": "y", "bins": 10})
	v := b.View(r, "table", "Bins")
	total := 0.0
	for _, row := range v.Table.Rows {
		total += row[2].(float64)
	}
	if total != 36 || len(v.Table.Rows) != 10 {
		t.Errorf("%v values in %d bins", total, len(v.Table.Rows))
	}
	b.Near(r, "standard_error", float64(r.Metrics["std"].Value)/6, 1e-12, "")
	b.File("bad.csv", "a,b\nx,y\n")
	b.Fail("data.describe", P{"file": "bad.csv"}, "no numeric column")
	b.File("deep.json", strings.Repeat("[", 100000))
	b.Fail("data.describe", P{"file": "deep.json"}, "")
}

func TestUncertainty(t *testing.T) {
	b := New(t)
	// P = V^2/R: relative u = sqrt((2 u_V/V)^2 + (u_R/R)^2).
	r := b.Run("data.uncertainty", P{"expression": "P = V^2/R", "unit": "mW", "quantities": []any{
		P{"name": "V", "value": "12 V", "uncertainty": "60 mV"}, P{"name": "R", "value": "1 kOhm", "uncertainty": "2 %", "distribution": "expanded"}}})
	b.Near(r, "value", 144, 1e-10, "mW")
	b.Near(r, "standard_uncertainty", 144*math.Hypot(2*0.005, 0.01), 1e-8, "mW")
	b.Near(r, "coverage_factor", 1.959963984540054, 1e-12, "")
	b.Near(r, "mc_standard_uncertainty", 144*math.Hypot(0.01, 0.01), 0.02, "mW")
	b.Near(r, "gum_valid", 1, 0, "")
	// The sum of two equal uniform distributions of half width 1 is triangular
	// on [-2, 2]: 95 % interval +-(2 - sqrt(0.2)) = 1.5528, not 1.96 sqrt(2/3).
	u := P{"value": 0.0, "uncertainty": 1.0, "distribution": "uniform"}
	r = b.Run("data.uncertainty", P{"expression": "a + b", "samples": 1000000, "quantities": []any{with(u, "a"), with(u, "b")}})
	b.Near(r, "standard_uncertainty", math.Sqrt(2.0/3), 1e-9, "")
	b.Near(r, "mc_high", 2-math.Sqrt(0.2), 0.005, "")
	// Correlated difference: u^2 = 1 + 1 - 2 r.
	n := P{"value": "5 V", "uncertainty": "1 V"}
	r = b.Run("data.uncertainty", P{"expression": "a - b", "quantities": []any{with(n, "a"), with(n, "b")}, "correlations": []any{P{"a": "a", "b": "b", "r": 0.92}}})
	b.Near(r, "standard_uncertainty", 0.4, 1e-9, r.Metrics["value"].Unit)
	b.Near(r, "mc_standard_uncertainty", 0.4, 0.003, r.Metrics["value"].Unit)
	// At a turning point the first-order formula gives 0 and must be flagged.
	r = b.Run("data.uncertainty", P{"expression": "x^2", "quantities": []any{P{"name": "x", "value": 0.0, "uncertainty": 1.0}}})
	b.Near(r, "gum_valid", 0, 0, "")
	b.Near(r, "mc_mean", 1, 0.01, "")
	// Welch-Satterthwaite with one component: dof stays, t quantile 2.776 for 4.
	r = b.Run("data.uncertainty", P{"expression": "2*x", "samples": 0, "quantities": []any{P{"name": "x", "value": "3 mm", "uncertainty": "0.1 mm", "dof": 4}}, "unit": "mm"})
	b.Near(r, "effective_dof", 4, 1e-9, "")
	b.Near(r, "expanded_uncertainty", 0.2*2.7764451051977987, 1e-9, "mm")
	r = b.Run("data.uncertainty", P{}) // the defaults: 12 V over 100 ohm
	b.Near(r, "value", 1.44, 1e-12, "W")
	b.Fail("data.uncertainty", P{"expression": "V + R", "quantities": []any{P{"name": "V", "value": "1 V"}, P{"name": "R", "value": "1 ohm"}}}, "units do not match")
	b.Fail("data.uncertainty", P{"expression": "V", "unit": "A", "quantities": []any{P{"name": "V", "value": "1 V"}}}, "cannot be shown in A")
	b.Fail("data.uncertainty", P{"expression": "V", "quantities": []any{P{"name": "V", "value": "1 V", "uncertainty": "1 A"}}}, "the uncertainty is in A")
	// An angular rate shown in Hz must carry a warning about 2 pi.
	r = b.Run("data.uncertainty", P{"expression": "w", "unit": "Hz", "quantities": []any{P{"name": "w", "value": "60 rpm", "uncertainty": "1 rpm"}}})
	if !strings.Contains(strings.Join(r.Warnings, " "), "2*pi") {
		t.Errorf("warnings %v", r.Warnings)
	}
}

func with(m P, name string) P {
	c := P{"name": name}
	for k, v := range m {
		c[k] = v
	}
	return c
}

func TestOptimise(t *testing.T) {
	b := New(t)
	r := b.Run("data.optimise", P{}) // Rosenbrock
	b.Near(r, "x", 1, 1e-6, "")
	b.Near(r, "y", 1, 1e-6, "")
	b.Near(r, "objective", 0, 1e-12, "")
	b.View(r, "field", "Objective over x and y")
	// Smallest can for one litre: r = (V/2 pi)^(1/3), h = 2 r.
	r = b.Run("data.optimise", P{"objective": "2*pi*r^2 + 2*pi*r*h", "constraints": "pi*r^2*h = V", "constants": P{"V": "1 L"}, "units": P{"objective": "cm^2"},
		"variables": []any{P{"name": "r", "min": "10 mm", "max": "200 mm"}, P{"name": "h", "min": "10 mm", "max": "400 mm"}}})
	rad := math.Cbrt(1e-3 / 2 / math.Pi)
	b.Near(r, "r", 1000*rad, 1e-3, "mm")
	b.Near(r, "h", 2000*rad, 2e-3, "mm")
	b.Near(r, "objective", 6*math.Pi*rad*rad*1e4, 1e-6, "cm^2")
	// Rastrigin has 11^2 local minima in this range.
	r = b.Run("data.optimise", P{"objective": "20 + x^2 + y^2 - 10*cos(2*pi*x) - 10*cos(2*pi*y)", "variables": []any{P{"name": "x", "min": -5.12, "max": 5.0}, P{"name": "y", "min": -5.12, "max": 4.9}}})
	b.Near(r, "objective", 0, 1e-9, "")
	r = b.Run("data.optimise", P{"objective": "x*y", "goal": "maximise", "constraints": "x + 2*y <= 10", "variables": []any{P{"name": "x", "min": 0.0, "max": 10.0}, P{"name": "y", "min": 0.0, "max": 10.0}}})
	b.Near(r, "objective", 12.5, 1e-6, "")
	b.Fail("data.optimise", P{"objective": "x", "constraints": "x >= 3", "variables": []any{P{"name": "x", "min": 0.0, "max": 1.0}}}, "no point satisfies")
}
