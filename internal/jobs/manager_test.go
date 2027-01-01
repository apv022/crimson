package jobs

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{ID: "test-sh", Name: "sh", Binaries: []string{"sh"}})
	// area estimates the integral of x^2 on [0,1] with the trapezoid rule, so
	// its error converges with order 2.
	op.Register(op.Func{S: op.Spec{ID: "test.area", Domain: "test", Title: "Area", Params: schema.Obj(
		schema.R("n", schema.Int("Intervals").Range(1, 100000)),
		schema.F("scale", schema.Num("Scale").With(1.0)),
		schema.F("notes", schema.FilePath("Notes")),
	)}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		n := env.Int("n")
		h := 1 / float64(n)
		sum := 0.5
		for i := 1; i < n; i++ {
			x := float64(i) * h
			sum += x * x
		}
		area := sum * h * env.Float("scale")
		r := &op.Result{}
		r.Set("area", op.M(area, "m^2", ""))
		r.Set("h", op.M(h, "m", ""))
		r.Add(op.PlotView("Points", "x", "m", "y", "m", op.Line("y", []float64{0, 1}, []float64{0, 1})))
		if _, err := env.Write("out.csv", []byte("a,b\n1,2\n")); err != nil {
			return nil, err
		}
		return r, nil
	}})
	op.Register(op.Func{S: op.Spec{ID: "test.sleep", Domain: "test", Title: "Sleep", Needs: []string{"test-sh"}, Params: schema.Obj(schema.F("seconds", schema.Num("s").With(30.0)))},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			t, err := env.Tool("test-sh")
			if err != nil {
				return nil, err
			}
			_, err = env.Exec(ctx, t, sandbox.Cmd{Args: []string{"-c", "i=0; while [ $i -lt " + jsonInt(env.Float("seconds")*20) + " ]; do echo tick $i; echo $i > tick; sleep 0.05; i=$((i+1)); done"}})
			return &op.Result{}, err
		}})
}

func init() {
	// parabola has its minimum 3 at x = 4.7e-9 F.
	op.Register(op.Func{S: op.Spec{ID: "test.parabola", Domain: "test", Title: "Parabola", Params: schema.Obj(
		schema.R("x", schema.Qty("x", "F")),
	)}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		u := env.Float("x")/4.7e-9 - 1
		r := &op.Result{}
		r.Set("y", op.M(3+u*u, "V", ""))
		r.Set("root", op.M(math.Sqrt(u), "", ""))
		return r, nil
	}})
}

func jsonInt(f float64) string { b, _ := json.Marshal(int(f)); return string(b) }

func newManager(t *testing.T) (*Manager, *project.Project) {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(events.NewHub(), tools.NewRegistry(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return m, p
}

func wait(t *testing.T, m *Manager, p *project.Project, id string) *Record {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r, err := m.Wait(ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	if !Terminal(r.Status) {
		t.Fatalf("run %s still %s", id, r.Status)
	}
	return r
}

var person = Actor{Kind: "person", Via: "test"}

func TestRunRecordsProvenanceAndChecks(t *testing.T) {
	m, p := newManager(t)
	if err := p.WriteBytes("data/notes.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	r, err := m.Submit(Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 10.0, "notes": "data/notes.txt"}, Actor: person,
		Checks: []checks.Check{{Metric: "area", Op: "within", Value: "0.3333 m^2", Tolerance: "1 %"}}})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded || r.Check != checks.Pass || len(r.Inputs) != 1 || r.Inputs[0].SHA256 == "" || len(r.Views) != 1 || len(r.Artifacts) != 1 || r.Artifacts[0].Path != "out.csv" {
		t.Fatalf("%+v %+v", r, r.Error)
	}
	v, err := LoadView(p, r.ID, 0, 0)
	if err != nil || v.Plot == nil {
		t.Fatal(v, err)
	}
	list, err := List(p, 0)
	if err != nil || len(list) != 1 || list[0].Status != Succeeded {
		t.Fatal(list, err)
	}
	// Rerun reproduces from the snapshot even though the project file changed.
	if err := p.WriteBytes("data/notes.txt", []byte("changed")); err != nil {
		t.Fatal(err)
	}
	again, err := m.Submit(Request{Project: p, Operation: r.Operation, Params: r.Params, Actor: person, RerunOf: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	again = wait(t, m, p, again.ID)
	if again.Metrics["area"].Value != r.Metrics["area"].Value || again.Inputs[0].SHA256 != r.Inputs[0].SHA256 {
		t.Fatalf("rerun differs: %+v", again)
	}
	// An approval bound to the old content refuses the new one.
	if _, err := m.Submit(Request{Project: p, Operation: r.Operation, Params: r.Params, Actor: person, ExpectInputs: map[string]string{"data/notes.txt": r.Inputs[0].SHA256}}); err == nil {
		t.Fatal("changed input accepted")
	}
}

func TestCancelPauseTimeout(t *testing.T) {
	m, p := newManager(t)
	r, err := m.Submit(Request{Project: p, Operation: "test.sleep", Actor: person})
	if err != nil {
		t.Fatal(err)
	}
	tick := filepath.Join(p.Root, "runs", r.ID, "work", "tick")
	waitFile(t, tick)
	if err := m.Pause(p, r.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	a, _ := os.ReadFile(tick)
	time.Sleep(400 * time.Millisecond)
	b, _ := os.ReadFile(tick)
	if string(a) != string(b) {
		t.Fatalf("still running while paused: %q %q", a, b)
	}
	if err := m.Resume(p, r.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	c, _ := os.ReadFile(tick)
	if string(c) == string(b) {
		t.Fatal("did not resume")
	}
	start := time.Now()
	if err := m.Cancel(p, r.ID); err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Cancelled || time.Since(start) > 10*time.Second {
		t.Fatalf("%s after %s", r.Status, time.Since(start))
	}
	text, _, err := Log(p, r.ID, 0, 0)
	if err != nil || !strings.Contains(text, "tick 0") {
		t.Fatal(text, err)
	}

	r, err = m.Submit(Request{Project: p, Operation: "test.sleep", Actor: person, Timeout: 700 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != TimedOut {
		t.Fatalf("status %s %+v", r.Status, r.Error)
	}
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for range 400 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("no " + path)
}

func TestSweepConvergence(t *testing.T) {
	m, p := newManager(t)
	r, err := m.Submit(Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 10.0}, Actor: person,
		Sweep: &study.Sweep{Param: "n", Values: []any{8.0, 16.0, 32.0, 64.0}}, Convergence: &study.Convergence{Metric: "area", Size: "n"},
		Checks: []checks.Check{{Metric: "extrapolated", Op: "within", Value: "0.33333333 m^2"}, {Metric: "area", Op: "within", Value: "0.3333 m^2", Tolerance: "3 %"}}})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded || len(r.Children) != 4 {
		t.Fatalf("%+v %+v", r, r.Error)
	}
	order := float64(r.Metrics["convergence_order"].Value)
	exact := float64(r.Metrics["extrapolated"].Value)
	if math.Abs(order-2) > 0.01 || math.Abs(exact-1.0/3) > 1e-9 {
		t.Fatalf("order %g exact %g %v", order, exact, r.Warnings)
	}
	if r.Check != checks.Pass || len(r.Checks) != 1 {
		t.Fatalf("a check on a sweep metric: %s %+v", r.Check, r.Checks)
	}
	child, err := m.Get(p, r.Children[0])
	if err != nil || len(child.Checks) != 1 || child.Parent != r.ID || child.Point.Index != 0 {
		t.Fatal(child, err)
	}
}

func TestOptimizeTarget(t *testing.T) {
	m, p := newManager(t)
	r, err := m.Submit(Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 1000.0}, Actor: person,
		Optimize: &study.Optimize{Param: "scale", From: 0.0, To: 10.0, Metric: "area", Goal: "target", Target: "1 m^2", Runs: 30}})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded {
		t.Fatalf("%+v", r.Error)
	}
	if got := float64(r.Metrics["best_scale"].Value); math.Abs(got-3) > 0.01 {
		t.Fatalf("best scale %g", got)
	}
}

func TestRecoverMarksOrphans(t *testing.T) {
	m, p := newManager(t)
	rec := &Record{Format: Format, ID: "20260101-000000-abcdef", Status: Running, Operation: "test.sleep", Created: time.Now(), Owner: &Owner{PID: 1, Start: "nope"}}
	if err := os.MkdirAll(filepath.Join(p.Root, "runs", rec.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := jsonx.WriteFile(filepath.Join(p.Root, "runs", rec.ID, "run.json"), rec, 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := m.Recover(p)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r, _ := ReadRecord(p, rec.ID)
	if r.Status != Interrupted {
		t.Fatalf("%+v", r)
	}
}

func TestLegacyRunsReadable(t *testing.T) {
	_, p := newManager(t)
	dir := filepath.Join(p.Root, "runs", "1700000000000-abcd1234")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"ok":true,"tool_id":"circuit","title":"ngspice transient","metadata":{},"signals":[{"label":"v(out)","unit":"V","time":[0,1],"values":[0,5]}]}`), 0o644)
	list, err := List(p, 0)
	if err != nil || len(list) != 1 || list[0].Status != Succeeded || !list[0].Legacy {
		t.Fatal(list, err)
	}
	v, err := LoadView(p, list[0].ID, 0, 0)
	if err != nil || v.Plot.Series[0].Y[1] != 5 {
		t.Fatal(v, err)
	}
}

func TestDecimateKeepsPeaks(t *testing.T) {
	n := 10000
	x, y := make([]float64, n), make([]float64, n)
	for i := range x {
		x[i] = float64(i)
	}
	y[5000] = 7
	dx, dy := Decimate(x, y, 100)
	if len(dx) > 110 || len(dx) != len(dy) {
		t.Fatal(len(dx))
	}
	found := false
	for _, v := range dy {
		if v == 7 {
			found = true
		}
	}
	if !found {
		t.Fatal("peak lost")
	}
}

// Folders that Crimson uses inside a run may not be filled from the project:
// Python would import a json.py next to a helper script, or run a .pth file
// from HOME.
func TestReservedInputFolders(t *testing.T) {
	m, p := newManager(t)
	for _, path := range []string{".crimson/json.py", ".home/.local/lib/python3.12/site-packages/x.pth", ".tmp/a", "./.crimson//json.py"} {
		if err := p.WriteBytes(path, []byte("import os\n")); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Submit(Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 1.0, "notes": path}, Actor: person}); err == nil {
			t.Errorf("%s was accepted as an input", path)
		}
	}
}

// A plan must not call a sweep ready when one of its values is refused.
func TestPlanChecksSweepValues(t *testing.T) {
	m, p := newManager(t)
	req := Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 10.0}, Sweep: &study.Sweep{Param: "n", Values: []any{8.0, 16.0}}}
	plan, err := m.Plan(req)
	if err != nil || plan.Runs != 2 {
		t.Fatal(plan, err)
	}
	req.Sweep = &study.Sweep{Param: "n", Values: []any{8.0, -1.0}}
	if _, err := m.Plan(req); err == nil || !strings.Contains(err.Error(), "sweep value -1") {
		t.Fatalf("err %v", err)
	}
	req.Sweep, req.Optimize = nil, &study.Optimize{Param: "n", From: 1.0, To: 5.0, Goal: "min"}
	if _, err := m.Plan(req); err == nil {
		t.Fatal("a search without a metric is not ready")
	}
}

// A capacitance is far below 1e-12 in absolute steps; the search used to round
// its points to 12 decimals and report the metric of another point.
func TestOptimizeSmallNumbers(t *testing.T) {
	m, p := newManager(t)
	for _, c := range []struct {
		from, to any
		scale    float64
	}{{1e-9, 1e-8, 1}, {"1 nF", "0.01 uF", 1e9}, {"1 nF", "10 nF", 1e9}} {
		r, err := m.Submit(Request{Project: p, Operation: "test.parabola", Params: map[string]any{"x": 1e-9}, Actor: person,
			Optimize: &study.Optimize{Param: "x", From: c.from, To: c.to, Metric: "y", Goal: "min", Runs: 30}})
		if err != nil {
			t.Fatal(err)
		}
		r = wait(t, m, p, r.ID)
		x, y := float64(r.Metrics["best_x"].Value)/c.scale, float64(r.Metrics["best_value"].Value)
		if r.Status != Succeeded || math.Abs(x/4.7e-9-1) > 1e-4 || math.Abs(y-3) > 1e-6 {
			t.Fatalf("%v to %v: best %g gives %g, %s %+v", c.from, c.to, x, y, r.Status, r.Error)
		}
	}
	r, err := m.Submit(Request{Project: p, Operation: "test.parabola", Params: map[string]any{"x": 1e-9}, Actor: person,
		Optimize: &study.Optimize{Param: "x", From: "10 nF", To: "20 nF", Metric: "y", Goal: "min"}})
	if err != nil {
		t.Fatal(err)
	}
	if r = wait(t, m, p, r.ID); !strings.Contains(strings.Join(r.Warnings, "\n"), "lower bound") {
		t.Fatalf("no warning about the bound: %q", r.Warnings)
	}
}

func TestUndefinedMetricWarns(t *testing.T) {
	m, p := newManager(t)
	r, err := m.Submit(Request{Project: p, Operation: "test.parabola", Params: map[string]any{"x": "1 nF"}, Actor: person,
		Checks: []checks.Check{{Metric: "root", Op: "<=", Value: 1.0}}})
	if err != nil {
		t.Fatal(err)
	}
	if r = wait(t, m, p, r.ID); len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "root") || r.Check != checks.Unknown {
		t.Fatalf("%q %q", r.Warnings, r.Check)
	}
}
