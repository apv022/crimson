package numerics

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/schema"
)

func TestLinear(t *testing.T) {
	b := New(t)
	// 4x-2y+z=11, -2x+4y-2z=-16, x-2y+4z=17 has the exact solution (1, -2, 3).
	r := b.Run("math.linear", P{"a": "4 -2 1; -2 4 -2; 1 -2 4", "b": "11; -16; 17"})
	for i, want := range []float64{1, -2, 3} {
		b.Near(r, []string{"x_1", "x_2", "x_3"}[i], want, 1e-13, "")
	}
	b.Near(r, "determinant", 36, 1e-12, "")
	if r.Metrics["method"].Text != "Cholesky" || r.Sandbox == "" || len(r.Solvers) == 0 {
		t.Errorf("%+v %+v", r.Metrics["method"], r.Solvers)
	}
	b.View(r, "plot", "Solution components")
	b.View(r, "field", "Matrix A")

	// The 8x8 Hilbert matrix has condition number 1.525757553806e10 (2-norm).
	rows := make([]string, 8)
	sums := make([]string, 8)
	for i := range rows {
		cells := make([]string, 8)
		for j := range cells {
			cells[j] = "1/" + strconv.Itoa(i+j+1)
		}
		rows[i] = strings.Join(cells, " ")
		sums[i] = strings.Join(cells, "+")
	}
	r = b.Run("math.linear", P{"a": strings.Join(rows, "\n"), "b": strings.Join(sums, " "), "method": "lu"})
	b.Near(r, "condition_number", 1.5257575538e10, 1e5, "")
	bound := float64(r.Metrics["relative_error_bound"].Value)
	if e := math.Abs(float64(r.Metrics["x_4"].Value) - 1); e > bound*3 || len(r.Warnings) == 0 {
		t.Errorf("error %g, bound %g, warnings %v", e, bound, r.Warnings)
	}

	// From files, with named constants and two right-hand sides.
	b.File("data/a.csv", "k11,k12\n2,1\n1,3\n").File("data/b.csv", "load [N];other\n3;1\n5;0\n")
	r = b.Run("math.linear", P{"a_file": "data/a.csv", "b_file": "data/b.csv", "b_column": "load"})
	b.Near(r, "x_1", 0.8, 1e-14, "")
	b.Near(r, "x_2", 1.4, 1e-14, "")
	if len(r.Inputs) != 2 {
		t.Errorf("inputs %v", r.Inputs)
	}
	r = b.Run("math.linear", P{"a": "2*k -k; -k k", "b": "[[0, 1],[10, 0]]", "constants": P{"k": "1 kN/m"}, "method": "qr"})
	b.Near(r, "x_2_1", 0.02, 1e-15, "")
	b.Near(r, "x_1_2", 0.001, 1e-16, "")

	b.Fail("math.linear", P{"a": "1 2; 2 4", "b": "1 2"}, "singular")
	b.Fail("math.linear", P{"a": "1 2; 2", "b": "1 2"}, "same number of columns")
	b.Fail("math.linear", P{"a": "1 2; 2 3", "b": "1 2 3"}, "2 rows but b has 3")
	b.Fail("math.linear", P{"a": "0 1; 1 0", "b": "1 2", "method": "cholesky"}, "positive definite")
}

func TestLeastSquares(t *testing.T) {
	b := New(t)
	// Line through (0,6), (1,0), (2,0), (3,2): the normal equations give 3.8 - 1.2 t.
	r := b.Run("math.leastsq", P{"a": "1 0; 1 1; 1 2; 1 3", "b": "6 0 0 2"})
	b.Near(r, "x_1", 3.8, 1e-13, "")
	b.Near(r, "x_2", -1.2, 1e-13, "")
	// Residuals 2.2, -2.6, -1.4, 1.8: sum of squares 16.8, two degrees of freedom.
	b.Near(r, "residual_norm", math.Sqrt(16.8), 1e-13, "")
	b.Near(r, "x_2_se", math.Sqrt(16.8/2/5), 1e-13, "")
	r = b.Run("math.leastsq", P{"a": "1 1; 2 2; 3 3", "b": "1 2 3"})
	b.Near(r, "rank", 1, 0, "")
	b.Near(r, "x_1", 0.5, 1e-14, "")
	r = b.Run("math.leastsq", P{"a": "1 0; 0 1", "b": "1 -1", "nonnegative": true})
	b.Near(r, "x_2", 0, 0, "")
}

func TestEigen(t *testing.T) {
	b := New(t)
	r := b.Run("math.eigen", P{"a": "2 -1 0; -1 2 -1; 0 -1 2"})
	for i := 1; i <= 3; i++ { // 2 - 2 cos(i pi/4)
		b.Near(r, "lambda_"+string(rune('0'+i)), 2-2*math.Cos(float64(i)*math.Pi/4), 1e-14, "")
	}
	r = b.Run("math.eigen", P{"a": "0 1; -4 -2"}) // s^2 + 2 s + 4
	b.Near(r, "lambda_1", -1, 1e-14, "")
	b.Near(r, "lambda_2_imag", math.Sqrt(3), 1e-14, "")
	b.Near(r, "complex_count", 2, 0, "")
	// Two masses, three springs: omega^2 = k/m and 3 k/m.
	r = b.Run("math.eigen", P{"a": "2*k -k; -k 2*k", "b": "m 0; 0 m", "meaning": "omega_squared", "constants": P{"k": "10 kN/m", "m": "2 kg"}})
	b.Near(r, "f_1", math.Sqrt(5000)/2/math.Pi, 1e-11, "Hz")
	b.Near(r, "f_2", math.Sqrt(15000)/2/math.Pi, 1e-11, "Hz")
	b.Fail("math.eigen", P{"a": "1 2 3; 4 5 6"}, "square")
}

func TestODE(t *testing.T) {
	b := New(t)
	// Damped oscillator: zeta = c/(2 sqrt(k m)) = 0.1, wn = 10 rad/s.
	r := b.Run("math.ode", P{"equations": "x'' = -k/m*x - c/m*x'", "initial": P{"x": "10 mm", "x'": 0.0},
		"constants": P{"k": "200 N/m", "m": "2 kg", "c": 4.0}, "end": "1.5 s", "units": P{"x": "mm"},
		"outputs": "energy = 0.5*m*x'^2 + 0.5*k*x^2"})
	wn, z := 10.0, 0.1
	wd := wn * math.Sqrt(1-z*z)
	tt := 1.5
	x := 10 * math.Exp(-z*wn*tt) * (math.Cos(wd*tt) + z*wn/wd*math.Sin(wd*tt))
	b.Near(r, "x_end", x, 1e-6, "mm")
	b.Near(r, "energy_max", 0.5*200*1e-4, 1e-12, "")
	if c := float64(r.Metrics["tolerance_change"].Value); c <= 0 || c > 1e-6 {
		t.Errorf("tolerance change %g", c)
	}
	if v := b.View(r, "plot", "x over time"); v.Plot.Y.Unit != "mm" {
		t.Errorf("%+v", v.Plot.Y)
	}
	// Free fall for 1 m: t = sqrt(2 h/g).
	r = b.Run("math.ode", P{"equations": "dh/dt = v\nv' = -9.81", "initial": P{"h": 1.0}, "end": 2.0, "stop": "h", "constants": P{}})
	b.Near(r, "stop_time", math.Sqrt(2/9.81), 1e-9, "s")
	b.Near(r, "h_end", 0, 1e-12, "")
	// Stiff: Van der Pol with mu = 1000 at t = 2000; reference y1 from the
	// Bari test set, 1.706167732170469.
	r = b.Run("math.ode", P{"equations": "y1' = y2; y2' = mu*(1-y1^2)*y2 - y1", "initial": P{"y1": 2.0, "y2": 0.0}, "constants": P{"mu": 1000.0}, "end": 2000.0, "method": "Radau"})
	b.Near(r, "y1_end", 1.706167732170469, 1e-5, "")
	b.Fail("math.ode", P{"equations": "x' = x^2", "initial": P{"x": 1.0}, "constants": P{}, "end": 2.0}, "stopped near t = ")
	b.Fail("math.ode", P{"equations": "x' = y", "constants": P{}}, "unknown name 'y'")
}

func TestRoots(t *testing.T) {
	b := New(t)
	r := b.Run("math.roots", P{"equations": "cos(x) = x", "from": 0.0, "to": 1.0})
	b.Near(r, "x_1", 0.7390851332151607, 1e-14, "") // Dottie number
	// tan has poles that change sign and must not count as roots; x = tan x: 4.493409457909064.
	r = b.Run("math.roots", P{"equations": "tan(x) = x", "from": 1.0, "to": 5.0})
	b.Near(r, "root_count", 1, 0, "")
	b.Near(r, "x_1", 4.493409457909064, 1e-12, "")
	r = b.Run("math.roots", P{"equations": "(x-1)^2*(x+2)", "from": -3.0, "to": 3.0})
	b.Near(r, "root_count", 2, 0, "") // one simple, one touching
	r = b.Run("math.roots", P{"equations": "x^2 + y^2 = r^2\ny = x", "guess": P{"x": 1.0, "y": 2.0}, "constants": P{"r": 2.0}})
	b.Near(r, "x", math.Sqrt2, 1e-12, "")
	b.Near(b.Run("math.roots", P{}), "x_1", 0.7390851332151607, 1e-14, "")
	b.Fail("math.roots", P{"equations": "x^2 + 1", "from": -5.0, "to": 5.0}, "no root")
	b.Fail("math.roots", P{"equations": "x^2 + 1", "guess": P{"x": 1.0}}, "no root")
}

func TestIntegrate(t *testing.T) {
	b := New(t)
	r := b.Run("math.integrate", P{"integrand": "exp(-x^2)", "limits": "x = -inf .. inf"})
	b.Near(r, "value", math.Sqrt(math.Pi), 1e-9, "")
	// Second moment of area of a 20 mm by 60 mm rectangle: b h^3/12 = 36 cm^4.
	r = b.Run("math.integrate", P{"integrand": "y^2", "limits": "x = 0 .. w\ny = -h/2 .. h/2", "constants": P{"w": "20 mm", "h": "60 mm"}, "unit": "cm^4"})
	b.Near(r, "value", 36, 1e-10, "cm^4")
	r = b.Run("math.integrate", P{"integrand": "1", "limits": "x = 0 .. 1; y = 0 .. x; z = 0 to x*y"})
	b.Near(r, "value", 0.125, 1e-12, "")
	r = b.Run("math.integrate", P{"integrand": "1/x", "limits": "x = 0 .. 1"})
	if len(r.Warnings) == 0 {
		t.Error("a divergent integral needs a warning")
	}
}

func TestSymbolic(t *testing.T) {
	b := New(t)
	cross := !Missing("maxima")
	agree := func(r *jobs.Record) {
		t.Helper()
		if e := float64(r.Metrics["check_error"].Value); !(e < 1e-9) || r.Metrics["check_points"].Value < 1 {
			t.Errorf("check %+v", r.Metrics)
		}
		if cross {
			if m, ok := r.Metrics["maxima_difference"]; !ok || !(float64(m.Value) < 1e-10) {
				t.Errorf("maxima %+v %v", m, r.Warnings)
			}
		}
	}
	r := b.Run("math.symbolic", P{"task": "differentiate", "expression": "x^2*sin(a*x)", "values": P{"x": 2.0, "a": 0.5}, "cross_check": cross})
	b.Near(r, "value", 4*math.Sin(1)+2*math.Cos(1), 1e-14, "")
	agree(r)
	r = b.Run("math.symbolic", P{"task": "integrate", "expression": "x*exp(-x)", "cross_check": cross})
	if got := r.Metrics["result"].Text; got != "(-x - 1)*exp(-x)" && got != "-(x + 1)*exp(-x)" {
		t.Errorf("result %q", got)
	}
	agree(r)
	r = b.Run("math.symbolic", P{"task": "integrate", "expression": "exp(-a*x^2)", "lower": "-inf", "upper": "inf", "assume": "positive", "cross_check": cross})
	if got := r.Metrics["result"].Text; got != "sqrt(pi)/sqrt(a)" {
		t.Errorf("result %q", got)
	}
	agree(r)
	r = b.Run("math.symbolic", P{"task": "solve", "expression": "x^2 + 2*x + 5 = 0", "assume": "complex", "cross_check": cross})
	b.Near(r, "x_1", -1, 1e-15, "")
	b.Near(r, "x_2_imag", 2, 1e-15, "")
	agree(r)
	r = b.Run("math.symbolic", P{"task": "solve", "expression": "x + y = 3\nx - y = 1", "variable": "x, y"})
	b.Near(r, "x_1", 2, 0, "")
	b.Near(r, "y_1", 1, 0, "")
	r = b.Run("math.symbolic", P{"task": "simplify", "expression": "sin(x)^2 + cos(x)^2", "cross_check": cross})
	b.Near(r, "value", 1, 0, "")
	r = b.Run("math.symbolic", P{"task": "factor", "expression": "x^3 - 1", "cross_check": cross})
	if got := r.Metrics["result"].Text; got != "(x - 1)*(x**2 + x + 1)" {
		t.Errorf("result %q", got)
	}
	agree(r)
	b.Fail("math.symbolic", P{"task": "integrate", "expression": "exp(sin(x))"}, "no closed form")
	b.Fail("math.symbolic", P{"task": "integrate", "expression": "1/x", "lower": "0", "upper": "1"}, "diverges")
}

// Text parameters must never run, whichever operation they reach.
func TestExpressionsAreNotCode(t *testing.T) {
	b := New(t)
	for _, bad := range []string{
		`__import__("os").system("touch pwned")`, `().__class__`, `x.__class__`, `[c for c in (1,)]`, `(lambda: 1)()`, `eval("1")`, `open("pwned","w")`,
		`exec("1")`, `x if x else 1`, `"a"*3`, `x[0]`, `f"{x}"`, `sin(x, y=1)`, `9^9^9^9^9`, `factorial(10^9)`, `1e999`, `print(1)`, `x := 3`, `sin`, `1 < 2`,
	} {
		o := P{"task": "simplify", "expression": bad}
		r := b.Wait(b.Submit("math.symbolic", o).ID)
		if r.Status == jobs.Succeeded {
			t.Errorf("%s was accepted: %v", bad, r.Metrics["result"].Text)
		}
		if r.Error != nil && strings.Contains(r.Error.Message, "Traceback") {
			t.Errorf("%s: %s", bad, r.Error.Message)
		}
	}
	for id, p := range map[string]P{
		"math.linear": {"a": `__import__("os").system("touch\tpwned")`, "b": "1"}, "math.ode": {"equations": `x' = __import__("os").system("touch pwned")`, "constants": P{}},
		"math.roots": {"equations": `x = open("pwned","w")`, "from": 0.0, "to": 1.0}, "math.integrate": {"integrand": "x", "limits": `x = 0 .. open("pwned","w")`},
	} {
		r := b.Wait(b.Submit(id, p).ID)
		if r.Status == jobs.Succeeded {
			t.Errorf("%s accepted code", id)
		}
	}
	found, _ := filepath.Glob(filepath.Join(b.Project.Root, "runs", "*", "work", "*pwned*"))
	if len(found) > 0 {
		t.Fatalf("code ran: %v", found)
	}
	// A project file must not be able to stand in for a Python module.
	b.File(".crimson/json.py", "open('pwned','w')\n1,2\n")
	if _, err := b.Manager.Submit(jobs.Request{Project: b.Project, Operation: "math.linear", Params: P{"a_file": ".crimson/json.py", "b": "1"}}); err == nil {
		t.Fatal("an input in a reserved folder was accepted")
	}
}

func TestScripts(t *testing.T) {
	png := "import crimson\nimport matplotlib.pyplot as plt\nx=[0,1,2]\nplt.plot(x,[0,1,4],label='sq'); plt.xlabel('t'); plt.title('Curve')\nplt.figure(); plt.imshow([[1,2],[3,4]])\n" +
		"crimson.metric('n', len(open('data/in.txt').read()), 'm')\nprint('hello from python')\nopen('out.csv','w').write('a\\n1\\n')\n"
	for _, c := range []struct{ lang, code, fail string }{
		{"python", png, "x = 1\nraise ValueError('broken')\n"},
		{"octave", "x = 0:2;\ncrimson_metric('n', numel(fileread('data/in.txt')), 'm');\nplot(x, x.^2); xlabel('t'); title('Curve');\nfigure; surf(peaks(8));\ndisp('hello from octave')\nfid = fopen('out.csv','w'); fputs(fid, \"a\\n1\\n\"); fclose(fid);\nclear all\n", "x = 1;\nerror('broken');\n"},
		{"julia", "Crimson.metric(\"n\", length(read(\"data/in.txt\", String)), \"m\")\nCrimson.plot(0:2, (0:2) .^ 2; label=\"sq\", title=\"Curve\")\nprintln(\"hello from julia\")\nwrite(\"out.csv\", \"a\\n1\\n\")\nval = 3\n", "x = 1\nerror(\"broken\")\n"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			b := New(t).File("data/in.txt", "12345")
			b.T = t
			r := b.Run("script."+c.lang, P{"code": c.code, "inputs": []any{"data/in.txt"}})
			b.Near(r, "n", 5, 0, "m")
			log, _, _ := jobs.Log(b.Project, r.ID, 0, 0)
			if !strings.Contains(log, "hello from "+c.lang) {
				t.Errorf("log %q", log)
			}
			v := b.View(r, "plot", "Curve")
			if s := v.Plot.Series[0]; len(s.Y) != 3 || s.Y[2] != 4 {
				t.Errorf("series %+v", s)
			}
			if c.lang != "julia" {
				img := b.View(r, "image", "Figure")
				if data, err := os.ReadFile(filepath.Join(b.Project.Root, "runs", r.ID, "work", img.File)); err != nil || len(data) < 1000 || string(data[1:4]) != "PNG" {
					t.Errorf("figure %v %d", err, len(data))
				}
			}
			ok := false
			for _, a := range r.Artifacts {
				ok = ok || a.Path == "out.csv"
			}
			if !ok {
				t.Errorf("artifacts %+v", r.Artifacts)
			}
			b.File("scripts/bad"+scriptExt(c.lang), c.fail)
			f := b.Fail("script."+c.lang, P{"file": "scripts/bad" + scriptExt(c.lang)}, "broken")
			if len(f.Diagnostics) != 1 || f.Diagnostics[0].Line != 2 {
				t.Errorf("diagnostics %+v", f.Diagnostics)
			}
			// No network inside the sandbox, and only the run folder is writable.
			if !strings.HasPrefix(f.Sandbox, "bubblewrap") && !strings.HasPrefix(f.Sandbox, "landlock") {
				t.Skipf("isolation is %q", f.Sandbox)
			}
		})
	}
}

func scriptExt(lang string) string {
	return map[string]string{"python": ".py", "octave": ".m", "julia": ".jl"}[lang]
}

func TestScriptCancel(t *testing.T) {
	b := New(t)
	r := b.Submit("script.python", P{"code": "import time\nprint('up', flush=True)\ntime.sleep(60)\n"})
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if log, _, _ := jobs.Log(b.Project, r.ID, 0, 0); strings.Contains(log, "up") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	start := time.Now()
	if err := b.Manager.Cancel(b.Project, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := b.Wait(r.ID); got.Status != jobs.Cancelled || time.Since(start) > 10*time.Second {
		t.Fatalf("%s after %s", got.Status, time.Since(start))
	}
}

func TestQuantityDefaultsResolve(t *testing.T) {
	if _, err := schema.Obj(constants()).ResolveObject(P{"constants": P{"k": "2 kN/m"}}); err != nil {
		t.Fatal(err)
	}
}

// Each of these used to succeed with a wrong number and no warning.
func TestNothingIsMissedQuietly(t *testing.T) {
	b := New(t)
	// A pulse of area 1 after a long quiet stretch.
	r := b.Run("math.ode", P{"equations": "x' = where(t > 500, where(t < 501, 1, 0), 0)", "initial": P{"x": 0.0}, "end": 1000.0})
	b.Near(r, "x_end", 1, 1e-4, "")
	// The stop expression is zero at the start; the throw lands at 2 v/g.
	r = b.Run("math.ode", P{"equations": "y'' = -9.81", "initial": P{"y": 0.0, "y'": 10.0}, "end": 5.0, "stop": "y"})
	b.Near(r, "stop_time", 20/9.81, 1e-9, "s")
	// Narrow peaks far from the first samples: w sqrt(pi) and sqrt(pi).
	r = b.Run("math.integrate", P{"integrand": "exp(-((x-500)/0.1)^2)", "limits": "x = 0 .. 1000"})
	b.Near(r, "value", 0.1*math.Sqrt(math.Pi), 1e-10, "")
	r = b.Run("math.integrate", P{"integrand": "exp(-(x-1000)^2)", "limits": "x = -inf .. inf"})
	b.Near(r, "value", math.Sqrt(math.Pi), 1e-9, "")
	r = b.Run("math.integrate", P{"integrand": "1/x", "limits": "x = 1 .. inf"})
	if len(r.Warnings) == 0 {
		t.Error("a divergent integral passed without a warning")
	}
}

func TestFalseRootsAreRefused(t *testing.T) {
	b := New(t)
	b.Fail("math.roots", P{"equations": "sign(x-0.3)", "from": -1.0, "to": 1.0}, "no root")
	// No real root, in units where any residual looks small, or after a start where it was huge.
	b.Fail("math.roots", P{"equations": "1e-12*x^2 = -4e-12", "guess": P{"x": 1.0}}, "no root")
	b.Fail("math.roots", P{"equations": "exp(x) = -1", "guess": P{"x": 20.0}}, "no root")
	b.Fail("math.roots", P{"equations": "x^2 + 1e-7 = 0", "guess": P{"x": 1.0}}, "no root")
	r := b.Run("math.roots", P{"equations": "(x-3)^2 = 0", "guess": P{"x": 1.0}})
	b.Near(r, "x", 3, 1e-6, "")
	r = b.Run("math.roots", P{"equations": "1e9*c - 1e18*c^2 = 0.2\nd = 2*c", "guess": P{"c": 1e-10, "d": 1e-10}})
	b.Near(r, "c", (1-math.Sqrt(0.2))/2*1e-9, 1e-20, "")
	if len(r.Warnings) != 0 {
		t.Errorf("warnings on a simple root: %q", r.Warnings)
	}
}
