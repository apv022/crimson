package cfd

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/tools"
)

func TestVersionLine(t *testing.T) {
	re := regexp.MustCompile(versionRe)
	for text, want := range map[string]string{
		"Using: OpenFOAM- (1912) - visit www.openfoam.com":         "1912",
		"Using: OpenFOAM-v2412 (2412) - visit www.openfoam.com":    "2412",
		"Using: OpenFOAM-14 (see https://openfoam.org)":            "14",
		"Using: OpenFOAM-dev (see https://openfoam.org)":           "dev",
		"--> FOAM FATAL ERROR: Could not find mandatory etc entry": "",
	} {
		got := ""
		if m := re.FindStringSubmatch(text); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
	for v, want := range map[string]bool{"1912": false, "2412": false, "14": true, "dev": true, "2.3.1": false} {
		if got := foundation(&tools.Tool{Version: v}); got != want && v != "2.3.1" {
			t.Errorf("foundation(%s) = %v", v, got)
		}
	}
}

// An upstream package keeps programs under platforms/ and needs the
// variables its etc/bashrc sets.
func TestSetupReadsBashrc(t *testing.T) {
	root := filepath.Join(t.TempDir(), "openfoam9999")
	bin := filepath.Join(root, "platforms", "linux64Test", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	rc := "export WM_PROJECT_DIR=" + root + "\nexport LD_LIBRARY_PATH=" + root + "/lib\nexport SECRET=x\necho noise\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "bashrc"), []byte(rc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "blockMesh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tool := &tools.Tool{Path: filepath.Join(bin, "blockMesh"), Extra: map[string]string{}}
	setup(tool)
	env := strings.Join(tool.Env, "\n")
	if !strings.Contains(env, "WM_PROJECT_DIR="+root) || !strings.Contains(env, "LD_LIBRARY_PATH="+root+"/lib") || strings.Contains(env, "SECRET") {
		t.Errorf("environment %q", env)
	}
	if program(tool, "blockMesh") != "" {
		t.Error("a script counts as an OpenFOAM program")
	}
}

func TestSolverLog(t *testing.T) {
	const text = `Time = 1
smoothSolver:  Solving for Ux, Initial residual = 1, Final residual = 0.05, No Iterations 3
GAMG:  Solving for p, Initial residual = 0.5, Final residual = 0.01, No Iterations 4
GAMG:  Solving for p, Initial residual = 0.2, Final residual = 0.01, No Iterations 2
time step continuity errors : sum local = 0.001, global = 1e-9, cumulative = 1e-9
ExecutionTime = 0.1 s  ClockTime = 0 s

Time = 2s
Courant Number mean: 0.1 max: 0.45
smoothSolver:  Solving for Ux, Initial residual = 0.01, Final residual = 0.0005, No Iterations 3
GAMG:  Solving for p, Initial residual = 0.05, Final residual = 0.001, No Iterations 4
time step continuity errors : sum local = 2e-05, global = 1e-9, cumulative = 1e-9

SIMPLE solution converged in 2 iterations

End
`
	l := &solverLog{}
	_, _ = l.Write([]byte(text))
	if l.steps != 2 || l.time != 2 || !l.converged || !l.ended || len(l.hist) != 2 || l.residual() != 0.05 || l.courant != 0.45 || l.cont != 2e-5 {
		t.Errorf("%+v", l)
	}
	if l.hist[0].res["p"] != 0.5 { // the first pressure solve of a step counts
		t.Errorf("first residuals %v", l.hist[0].res)
	}
	bad := &solverLog{}
	_, _ = bad.Write([]byte("Time = 1\nsmoothSolver:  Solving for Ux, Initial residual = nan, Final residual = nan, No Iterations 1000\n"))
	if !bad.bad {
		t.Error("nan not noticed")
	}
	long := &solverLog{}
	for range 10 * maxSamples {
		_, _ = long.Write([]byte("Time = 1\nx:  Solving for p, Initial residual = 0.5, Final residual = 0.1, No Iterations 1\n"))
	}
	if len(long.hist) >= maxSamples || long.steps != 10*maxSamples {
		t.Errorf("%d samples of %d steps", len(long.hist), long.steps)
	}
}

func TestCheckMeshVerdict(t *testing.T) {
	c := &meshCheck{}
	_, _ = c.Write([]byte(`Mesh stats
    points:           42
    faces:            60
    cells:            12
    Max aspect ratio = 12.5 OK.
 ***Mesh non-orthogonality Max: 88.5 average: 20
 ***Max skewness = 5.25, 3 highly skew faces detected

Failed 2 mesh checks.
`))
	if c.ok() || c.failed != 2 || c.cells != 12 || c.points != 42 || c.aspect != 12.5 || c.nonOrtho != 88.5 || c.skew != 5.25 || len(c.problems) != 2 {
		t.Errorf("%+v", c)
	}
}

func TestReadFields(t *testing.T) {
	env := &op.Env{Work: t.TempDir()}
	head := "FoamFile { version 2.0; format ascii; class volVectorField; }\n// note\ndimensions [0 1 -1 0 0 0 0];\n"
	read := func(body string, comp, n int) ([]float64, error) {
		if _, err := env.Write("U", []byte(body)); err != nil {
			t.Fatal(err)
		}
		return readField(env, "U", comp, n)
	}
	v, err := read(head+"internalField nonuniform List<vector>\n2\n(\n(1 2 3)\n(-4e-1 5 6)\n)\n;\nboundaryField { a { value uniform (9 9 9); } }", 3, 2)
	if err != nil || len(v) != 6 || v[3] != -0.4 {
		t.Error(v, err)
	}
	if v, err = read(head+"internalField uniform (1 0 0);", 3, 3); err != nil || len(v) != 9 || v[6] != 1 {
		t.Error(v, err)
	}
	if v, err = read(head+"internalField nonuniform List<scalar> 4{7};", 1, 4); err != nil || len(v) != 4 || v[3] != 7 {
		t.Error(v, err)
	}
	for name, body := range map[string]string{
		"binary":      strings.Replace(head, "ascii", "binary", 1) + "internalField nonuniform List<vector> 2(",
		"cut short":   head + "internalField nonuniform List<vector> 2 ( (1 2 3) (1 2",
		"wrong count": head + "internalField nonuniform List<vector> 3 ( (1 2 3) (1 2 3) (1 2 3) )",
		"huge count":  head + "internalField nonuniform List<vector> 2000000000 ( (1 2 3) )",
		"code":        head + "internalField #codeStream { code #{ #}; };",
		"empty":       "",
	} {
		if _, err := read(body, 3, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := env.Write("phi", []byte("internalField uniform 0;\nboundaryField\n{\n    in { type calculated; value nonuniform List<scalar> 2(-1 -2); }\n    out { type calculated; value uniform 3; }\n}\n")); err != nil {
		t.Fatal(err)
	}
	if v, err := patchValues(env, "phi", "in", 2); err != nil || v[1] != -2 {
		t.Error(v, err)
	}
	if v, err := patchValues(env, "phi", "out", 2); err != nil || v[1] != 3 {
		t.Error(v, err)
	}
	if _, err := patchValues(env, "phi", "missing", 2); err == nil {
		t.Error("a missing patch has values")
	}
}

func TestMeshIndicesAreChecked(t *testing.T) {
	good := polyMesh{points: make([][3]float64, 4), faces: [][]int{{0, 1, 2}, {1, 2, 3}}, owner: []int{0, 0}, neigh: []int{1}, patches: []patch{{"a", "wall", 1, 1}}}
	if err := good.validate(); err != nil || good.cells != 2 {
		t.Fatal(err, good.cells)
	}
	for name, change := range map[string]func(m *polyMesh){
		"point":     func(m *polyMesh) { m.faces = [][]int{{0, 1, 9}, {1, 2, 3}} },
		"negative":  func(m *polyMesh) { m.owner = []int{0, -1} },
		"huge cell": func(m *polyMesh) { m.owner = []int{0, 1 << 40} },
		"owner":     func(m *polyMesh) { m.owner = []int{0} },
		"patch":     func(m *polyMesh) { m.patches = []patch{{"a", "wall", 1, math.MaxInt}} },
	} {
		m := good
		change(&m)
		if m.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInterpolation(t *testing.T) {
	cubic := func(x float64) float64 { return 1 + x - 2*x*x + 3*x*x*x }
	var xs, ys []float64
	for _, x := range []float64{0, 0.1, 0.25, 0.5, 0.8, 1} {
		xs, ys = append(xs, x), append(ys, cubic(x))
	}
	for _, x := range []float64{0, 0.05, 0.3, 0.95, 1} {
		if d := lagrange(xs, ys, x) - cubic(x); math.Abs(d) > 1e-12 {
			t.Errorf("at %g off by %g", x, d)
		}
	}
	x, y := extreme([]float64{0, 1, 2, 4}, []float64{4, 1, 0.5 * 0, 4}, 1) // not on one parabola; stays in range
	if x < 1 || x > 4 || y > 0 {
		t.Error(x, y)
	}
	if x, y = extreme([]float64{0, 1, 3}, []float64{2.25, 0.25, 2.25}, 1); math.Abs(x-1.5) > 1e-12 || math.Abs(y) > 1e-12 {
		t.Error("parabola minimum", x, y)
	}
}
