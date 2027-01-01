package physics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

type bench struct {
	*testing.T
	m *jobs.Manager
	p *project.Project
}

func newBench(t *testing.T) bench {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	m := jobs.NewManager(events.NewHub(), tools.NewRegistry(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return bench{t, m, p}
}

func needScipy(t *testing.T) {
	t.Helper()
	if _, err := tools.NewRegistry().Python("numpy", "scipy"); err != nil {
		t.Skip(err)
	}
}

func (b bench) submit(req jobs.Request) *jobs.Record {
	b.Helper()
	req.Project, req.Actor = b.p, jobs.Actor{Kind: "person", Via: "test"}
	r, err := b.m.Submit(req)
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil {
		b.Fatal(err)
	}
	if r.Status != jobs.Succeeded {
		b.Fatalf("%s: %s %+v", r.Operation, r.Status, r.Error)
	}
	return r
}

// run executes an operation with JSON parameters and requires success.
func (b bench) run(id, params string) *jobs.Record {
	b.Helper()
	return b.submit(jobs.Request{Operation: id, Params: parse(b.T, params)})
}

func (b bench) fails(id, params, want string) {
	b.Helper()
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: id, Params: parse(b.T, params)})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil {
			b.Fatal(err)
		}
		if r.Status != jobs.Failed || r.Error == nil {
			b.Fatalf("%s %s: status %s, want a failure", id, params, r.Status)
		}
		if !strings.Contains(r.Error.Message, want) {
			b.Fatalf("%s: error %q does not mention %q", id, r.Error.Message, want)
		}
		return
	}
	if !strings.Contains(err.Error(), want) {
		b.Fatalf("%s: error %q does not mention %q", id, err, want)
	}
}

func parse(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err, s)
	}
	return m
}

func metric(t *testing.T, r *jobs.Record, name string) float64 {
	t.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		t.Fatalf("no metric %s in %v", name, r.Metrics)
	}
	return float64(m.Value)
}

func near(t *testing.T, r *jobs.Record, name string, want, tol float64) {
	t.Helper()
	if got := metric(t, r, name); !(math.Abs(got-want) <= tol) {
		t.Errorf("%s = %.12g, want %.12g within %g", name, got, want, tol)
	}
}

func below(t *testing.T, r *jobs.Record, name string, limit float64) {
	t.Helper()
	if got := metric(t, r, name); !(got >= 0 && got <= limit) {
		t.Errorf("%s = %g, want at most %g", name, got, limit)
	}
}

func (b bench) view(r *jobs.Record, kind string) *op.View {
	b.Helper()
	for _, v := range r.Views {
		if v.Type == kind {
			view, err := jobs.LoadView(b.p, r.ID, v.Index, 0)
			if err != nil {
				b.Fatal(err)
			}
			return view
		}
	}
	b.Fatalf("no %s view", kind)
	return nil
}

func TestMassSpring(t *testing.T) {
	b := newBench(t)
	// Free response against the closed form: undamped, under-, critically and
	// over-damped (critical damping of m=1, k=40 is 2 sqrt(40)).
	for _, c := range []string{"0", "2", "12.649110640673518", "40"} {
		r := b.run("physics.mass-spring", `{"duration":10,"dt":0.013,"masses":[{"name":"m","mass":1,"x0":0.1,"v0":0.3}],"springs":[{"a":"wall","b":"m","k":40,"c":`+c+`}]}`)
		below(t, r, "closed_form_error", 1e-6)
		below(t, r, "energy_balance_error", 1e-6)
		near(t, r, "frequency_1", math.Sqrt(40)/(2*math.Pi), 1e-12)
	}
	// Steady driven amplitude: F / sqrt((k - m w^2)^2 + (c w)^2).
	r := b.run("physics.mass-spring", `{"duration":60,"dt":0.01,"masses":[{"name":"m","mass":2}],"springs":[{"a":"m","b":"wall","k":200,"c":3}],"drive":{"target":"m","amplitude":5,"frequency":1.3}}`)
	w := 2 * math.Pi * 1.3
	near(t, r, "amplitude_m", 5/math.Hypot(200-2*w*w, 3*w), 1e-6)
	below(t, r, "energy_balance_error", 1e-6)
	// Three equal masses between walls: f_j = (1/pi) sqrt(k/m) sin(j pi/8).
	r = b.run("physics.mass-spring", `{"duration":1,"masses":[{"name":"a","mass":1,"x0":0.01},{"name":"b","mass":1},{"name":"c","mass":1}],
		"springs":[{"a":"wall","b":"a","k":100},{"a":"a","b":"b","k":100},{"a":"b","b":"c","k":100},{"a":"c","b":"wall","k":100}]}`)
	for j, name := range []string{"frequency_1", "frequency_2", "frequency_3"} {
		near(t, r, name, 10/math.Pi*math.Sin(float64(j+1)*math.Pi/8), 1e-10)
	}
	if a := b.view(r, op.ViewAnim).Anim; len(a.Shapes) != 7 || len(a.Shapes[0].Frames) != len(a.Time) {
		t.Errorf("animation: %d shapes", len(a.Shapes))
	}
}

const quarterCar = `"duration":3,"dt":0.002,"masses":[{"name":"wheel","mass":40},{"name":"body","mass":250,"x0":0.05}],
	"springs":[{"a":"wall","b":"wheel","k":160000},{"a":"wheel","b":"body","k":16000,"c":1000}],"drive":{"target":"body","amplitude":100,"frequency":1.5}`

func TestMassSpringSolversAgree(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	own := b.run("physics.mass-spring", `{"solver":"builtin",`+quarterCar+`}`)
	ref := b.run("physics.mass-spring", `{"solver":"scipy",`+quarterCar+`}`)
	for _, name := range []string{"peak_wheel", "peak_body", "final_wheel", "final_body", "amplitude_body"} {
		near(t, own, name, metric(t, ref, name), 1e-8)
	}
	below(t, ref, "energy_balance_error", 1e-8)
	if len(ref.Solvers) == 0 || ref.Solvers[0].Version == "" {
		t.Error("the SciPy run did not record its interpreter")
	}
}

func TestMassSpringRejects(t *testing.T) {
	b := newBench(t)
	b.fails("physics.mass-spring", `{"masses":[]}`, "at least one mass")
	b.fails("physics.mass-spring", `{"masses":[{"name":"m","mass":0}]}`, "greater than zero")
	b.fails("physics.mass-spring", `{"masses":[{"name":"wall","mass":1}]}`, "reserved")
	b.fails("physics.mass-spring", `{"masses":[{"name":"m","mass":1}],"springs":[{"a":"wall","b":"ghost"}]}`, "ghost")
	b.fails("physics.mass-spring", `{"masses":[{"name":"m","mass":1}],"drive":{"target":"x","amplitude":1}}`, "drive target")
	b.fails("physics.mass-spring", `{"duration":1000,"dt":0.001,"masses":[{"name":"m","mass":1}]}`, "limit")
}

func TestMassSpringCancel(t *testing.T) {
	b := newBench(t)
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "physics.mass-spring", Params: parse(t, `{"duration":1000,"dt":0.02,"masses":[{"name":"m","mass":1,"x0":1}],"springs":[{"a":"wall","b":"m","k":1e8}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := b.m.Cancel(b.p, r.ID); err != nil {
		t.Fatal(err)
	}
	if r, err = b.m.Wait(context.Background(), b.p, r.ID); err != nil || r.Status != jobs.Cancelled {
		t.Fatal(r.Status, err)
	}
}

func TestProjectile(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	const g = 9.81
	r := b.run("physics.projectile", `{"speed":"108 km/h","angle":"40 deg"}`)
	sin, cos := math.Sincos(40 * math.Pi / 180)
	near(t, r, "apogee", 900*sin*sin/(2*g), 1e-8)
	near(t, r, "flight_time", 60*sin/g, 1e-8)
	near(t, r, "range", 1800*sin*cos/g, 1e-7)
	near(t, r, "impact_speed", 30, 1e-8)
	// From a height h: t = (vy + sqrt(vy^2 + 2 g h)) / g.
	r = b.run("physics.projectile", `{"speed":10,"angle":0,"height":20}`)
	near(t, r, "flight_time", math.Sqrt(40/g), 1e-8)
	near(t, r, "apogee", 20, 1e-12)
	// Vertical with quadratic drag q: height ln(1 + q v^2 / g) / (2 q) and
	// impact speed v / sqrt(1 + q v^2 / g).
	r = b.run("physics.projectile", `{"speed":30,"angle":90,"drag":"0.01 1/m"}`)
	near(t, r, "apogee", math.Log(1+0.01*900/g)/0.02, 1e-7)
	near(t, r, "impact_speed", 30/math.Sqrt(1+0.01*900/g), 1e-7)
	if a := b.view(r, op.ViewAnim).Anim; len(a.Time) < 100 {
		t.Errorf("animation has %d frames", len(a.Time))
	}
	b.fails("physics.projectile", `{"speed":-1}`, "greater than zero")
	b.fails("physics.projectile", `{"speed":1,"duration":30,"dt":1e-5}`, "limit")
}

func TestLaunchSpeedSweep(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	s, err := convertScene([]byte(`{"tool":"experiment","params":{"speed_min":15,"speed_max":45,"samples":4,"minimum_apogee":20,"angle":45}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := b.submit(jobs.FromStudy(b.p, s, jobs.Actor{}))
	if r.Status != jobs.Succeeded || len(r.Children) != 4 || r.Check != checks.Fail {
		t.Fatalf("%s, %d runs, checks %q", r.Status, len(r.Children), r.Check)
	}
	// Apogee is v^2 / (4 g) at 45 degrees; 28.01 m/s is needed for 20 m.
	for i, id := range r.Children {
		c, err := jobs.ReadRecord(b.p, id)
		if err != nil {
			t.Fatal(err)
		}
		v := 15 + 10*float64(i)
		near(t, c, "apogee", v*v/(4*9.81), 1e-8)
		want := checks.Fail
		if v > 28.1 {
			want = checks.Pass
		}
		if c.Check != want {
			t.Errorf("v = %g: check %s, want %s", v, c.Check, want)
		}
	}
}

func TestPlanarBodies(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// Constant force through the centre and a pure torque: closed forms.
	r := b.run("physics.planar-bodies", `{"duration":1,"dt":0.3,"bodies":[
		{"name":"Pushed","x":1,"y":2,"theta":0.3,"vx":2,"vy":-1,"omega":0.5,"mass":2,"inertia":4,"gravity":0,"torque":8,"forces":[{"fx":4}]},
		{"name":"Falling","x":-2,"y":3,"vx":1,"vy":2,"mass":4,"inertia":1,"forces":[{"fx":4,"fy":8}]}]}`)
	near(t, r, "pushed_final_x", 4, 1e-9)
	near(t, r, "pushed_final_y", 1, 1e-9)
	near(t, r, "pushed_final_theta", 0.3+0.5+1, 1e-9)
	near(t, r, "falling_final_x", -0.5, 1e-9)
	near(t, r, "falling_final_y", 5+0.5*(2-9.81), 1e-9)
	near(t, r, "falling_final_vy", 2+2-9.81, 1e-9)
	below(t, r, "energy_balance_error", 1e-9)
	// A force F at a lever a turns the body like a pendulum: from rest at
	// theta0, I omega^2 / 2 = F a (cos theta - cos theta0).
	r = b.run("physics.planar-bodies", `{"duration":0.7,"dt":0.05,"bodies":[{"name":"b","mass":1,"inertia":2,"gravity":0,"theta":"90 deg","forces":[{"fx":3,"point_x":2}]}]}`)
	near(t, r, "final_omega", -math.Sqrt(6*math.Cos(metric(t, r, "final_theta"))), 1e-8)
	below(t, r, "energy_balance_error", 1e-9)
	if v := b.view(r, op.ViewAnim).Anim; v.Shapes[0].Kind != "rect" || v.Time[len(v.Time)-1] != 0.7 {
		t.Error("the animation must end at the requested duration")
	}
	b.fails("physics.planar-bodies", `{"bodies":[{"name":"a","mass":1,"inertia":1},{"name":"A","mass":1,"inertia":1}]}`, "different")
}

func TestPendulumPeriod(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// T/T0 = 2 K(sin^2(theta0/2)) / pi. Values from K(m) computed with the
	// arithmetic-geometric mean below, not with SciPy.
	for _, deg := range []float64{1, 45, 90, 150, 179} {
		r := b.submit(jobs.Request{Operation: "physics.pendulum", Params: map[string]any{"angle": deg, "duration": 60.0}})
		x, y := 1.0, math.Cos(deg*math.Pi/360)
		for range 40 {
			x, y = (x+y)/2, math.Sqrt(x*y)
		}
		exact := 2 * math.Pi * math.Sqrt(1/9.81) / x
		near(t, r, "period", exact, 1e-6*exact)
		near(t, r, "exact_period", exact, 1e-12*exact)
		below(t, r, "energy_balance_error", 1e-8)
	}
	r := b.run("physics.pendulum", `{"angle":5,"damping":0.2,"duration":30}`)
	below(t, r, "energy_balance_error", 1e-8)
	if _, ok := r.Metrics["exact_period"]; ok {
		t.Error("the elliptic formula does not hold with damping")
	}
	r = b.run("physics.pendulum", `{"angle":0,"omega":10}`)
	if _, ok := r.Metrics["period"]; ok || len(r.Warnings) == 0 {
		t.Error("a rotating pendulum has no swing period")
	}
}

// doublePendulum integrates the textbook equations in the two angles.
func doublePendulum(a1, a2, l1, l2, m1, m2, g, duration float64) (float64, float64) {
	y := [4]float64{a1, a2, 0, 0}
	f := func(y [4]float64) [4]float64 {
		d := y[0] - y[1]
		s, c := math.Sincos(d)
		den := 2*m1 + m2 - m2*math.Cos(2*d)
		w1 := (-g*(2*m1+m2)*math.Sin(y[0]) - m2*g*math.Sin(y[0]-2*y[1]) - 2*s*m2*(y[3]*y[3]*l2+y[2]*y[2]*l1*c)) / (l1 * den)
		w2 := 2 * s * (y[2]*y[2]*l1*(m1+m2) + g*(m1+m2)*math.Cos(y[0]) + y[3]*y[3]*l2*m2*c) / (l2 * den)
		return [4]float64{y[2], y[3], w1, w2}
	}
	const n = 200000
	h := duration / n
	add := func(y, k [4]float64, h float64) [4]float64 {
		for i := range y {
			y[i] += h * k[i]
		}
		return y
	}
	for range n {
		k1 := f(y)
		k2 := f(add(y, k1, h/2))
		k3 := f(add(y, k2, h/2))
		k4 := f(add(y, k3, h))
		for i := range y {
			y[i] += h / 6 * (k1[i] + 2*k2[i] + 2*k3[i] + k4[i])
		}
	}
	return y[0], y[1]
}

func TestLinkage(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// Double pendulum from 120 and -30 degrees against the angle equations.
	a1, a2 := 120*math.Pi/180, -30*math.Pi/180
	at := func(a1, a2 float64) (x1, y1, x2, y2 float64) {
		x1, y1 = math.Sin(a1), -math.Cos(a1)
		return x1, y1, x1 + 0.7*math.Sin(a2), y1 - 0.7*math.Cos(a2)
	}
	x1, y1, x2, y2 := at(a1, a2)
	point := func(name string, m, x, y float64) map[string]any {
		return map[string]any{"name": name, "mass": m, "x": x, "y": y}
	}
	pivot := map[string]any{"name": "pivot", "fixed": true, "x": 0.0, "y": 0.0}
	r := b.submit(jobs.Request{Operation: "physics.linkage", Params: map[string]any{"duration": 5.0,
		"points": []any{pivot, point("one", 2, x1, y1), point("two", 1, x2, y2)},
		"rods":   []any{map[string]any{"a": "pivot", "b": "one"}, map[string]any{"a": "one", "b": "two"}}}})
	e1, e2 := doublePendulum(a1, a2, 1, 0.7, 2, 1, 9.81, 5)
	x1, y1, x2, y2 = at(e1, e2)
	near(t, r, "final_x_one", x1, 1e-5)
	near(t, r, "final_y_one", y1, 1e-5)
	near(t, r, "final_x_two", x2, 1e-5)
	near(t, r, "final_y_two", y2, 1e-5)
	near(t, r, "degrees_of_freedom", 2, 0)
	below(t, r, "energy_drift", 1e-7)
	below(t, r, "constraint_error", 1e-7)
	// Released from horizontal, a pendulum's rod carries at most 3 m g.
	r = b.run("physics.linkage", `{"duration":2,"dt":0.001,"points":[{"name":"p","fixed":true,"x":0,"y":0},{"name":"bob","mass":2,"x":1,"y":0}],"rods":[{"a":"p","b":"bob"}]}`)
	near(t, r, "max_force_p_bob", 3*2*9.81, 1e-3)
	// A parallelogram four-bar with a redundant fifth rod still has one freedom.
	four := `"points":[{"name":"a","fixed":true,"x":0,"y":0},{"name":"b","fixed":true,"x":2,"y":0},{"name":"c","x":0.6,"y":-0.8},{"name":"d","x":2.6,"y":-0.8}],"rods":[{"a":"a","b":"c"},{"a":"b","b":"d"},{"a":"c","b":"d"}]`
	r = b.run("physics.linkage", `{"duration":3,`+four+`}`)
	near(t, r, "degrees_of_freedom", 1, 0)
	below(t, r, "energy_drift", 1e-7)
	if v := b.view(r, op.ViewAnim).Anim; len(v.Shapes) != 7 {
		t.Errorf("%d shapes", len(v.Shapes))
	}
	b.fails("physics.linkage", `{"points":[{"name":"a","fixed":true,"x":0,"y":0},{"name":"b","x":1,"y":0,"vx":1}],"rods":[{"a":"a","b":"b"}]}`, "stretch")
	b.fails("physics.linkage", `{"points":[{"name":"a","x":0,"y":0},{"name":"b","x":1,"y":0}],"rods":[{"a":"a","b":"q"}]}`, "no point")
}

func TestRotation3D(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// Axisymmetric body: omega precesses in the body at (I3-I1)/I1 * omega_z.
	r := b.run("physics.rotation-3d", `{"ix":2,"iy":2,"iz":3,"omega_x":0.5,"omega_z":4,"duration":10}`)
	near(t, r, "final_omega_x", 0.5*math.Cos(0.5*4*10), 1e-7)
	near(t, r, "final_omega_y", 0.5*math.Sin(0.5*4*10), 1e-7)
	near(t, r, "half_period", math.Pi/2, 1e-7)
	below(t, r, "momentum_drift", 1e-8)
	below(t, r, "energy_balance_error", 1e-8)
	// Spin about the middle axis flips over; about the largest it does not.
	r = b.run("physics.rotation-3d", `{"ix":1,"iy":2,"iz":2.5,"omega_x":0.01,"omega_y":5,"omega_z":0.01,"duration":40}`)
	below(t, r, "half_period_error", 1e-6)
	below(t, r, "momentum_drift", 1e-7)
	below(t, r, "energy_balance_error", 1e-7)
	if metric(t, r, "max_tilt_z") < 170 {
		t.Error("the body z axis should turn over when the middle axis flips")
	}
	if h := metric(t, r, "half_period"); h < 1 || h > 20 {
		t.Errorf("half period %g", h)
	}
	r = b.run("physics.rotation-3d", `{"ix":1,"iy":2,"iz":2.5,"omega_x":0.01,"omega_y":0.01,"omega_z":5,"duration":40}`)
	below(t, r, "max_tilt_z", 1)
	// A torque about one principal axis: omega = tau t / I.
	r = b.run("physics.rotation-3d", `{"ix":1,"iy":2,"iz":2.5,"torque_y":3,"duration":4}`)
	near(t, r, "final_omega_y", 6, 1e-9)
	below(t, r, "energy_balance_error", 1e-8)
	b.fails("physics.rotation-3d", `{"ix":1,"iy":1,"iz":3}`, "moments of inertia")
}

func TestHeat1D(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// Generation between two walls at 100 degC: peak rise q L^2 / (8 k). The
	// cell-centred scheme is second order, so refinement shows order 2.
	s := &study.Study{Operation: "physics.heat-1d", Params: parse(t, `{"length":0.1,"conductivity":20,"source":"4 MW/m^3","probe":0.05,"cells":10,
		"left":{"type":"temperature","temperature":100},"right":{"type":"temperature","temperature":"373.15 K"}}`),
		Sweep: &study.Sweep{Param: "cells", Values: []any{11.0, 21.0, 41.0, 81.0}}, Convergence: &study.Convergence{Metric: "probe_temperature", Size: "n"}}
	r := b.submit(jobs.FromStudy(b.p, s, jobs.Actor{}))
	near(t, r, "convergence_order", 2, 0.05)
	near(t, r, "extrapolated", 100+4e6*0.01/(8*20), 0.01)
	// Plane wall between fluids: q = dT / (1/h1 + L/k + 1/h2).
	r = b.run("physics.heat-1d", `{"length":0.2,"conductivity":0.8,"left":{"type":"convection","temperature":20,"h":8},"right":{"type":"convection","temperature":-5,"h":25}}`)
	near(t, r, "heat_in_left", 25/(1.0/8+0.2/0.8+1.0/25), 1e-8)
	near(t, r, "probe_temperature", 20-25/(1.0/8+0.25+1.0/25)/8, 1e-9)
	below(t, r, "heat_balance_error", 1e-9)
	below(t, r, "relative_error", 1e-10)
	// Transient cooling by convection, insulated on the left (half a wall of
	// thickness 2L). Biot number h L / k = 1, Fourier number 1: the tabulated
	// one-term values are zeta = 0.8603, C = 1.1191, so theta = 0.5339.
	r = b.run("physics.heat-1d", `{"mode":"transient","length":0.1,"conductivity":10,"density":1000,"heat_capacity":1000,"initial":100,"duration":1000,"dt":10,"cells":200,
		"right":{"type":"convection","temperature":0,"h":100}}`)
	near(t, r, "probe_temperature", 53.39, 0.02)
	near(t, r, "exact_probe_temperature", 53.39, 0.02)
	below(t, r, "relative_error", 1e-5)
	// Every mix of boundary conditions against the series solution.
	for _, edges := range []string{
		`"left":{"type":"temperature","temperature":80},"right":{"type":"flux","flux":2000}`,
		`"left":{"type":"flux","flux":-500},"right":{"type":"temperature","temperature":0}`,
		`"left":{"type":"convection","temperature":60,"h":40},"right":{"type":"temperature","temperature":10}`,
	} {
		r = b.run("physics.heat-1d", `{"mode":"transient","length":0.05,"conductivity":15,"source":1e5,"duration":120,"cells":200,"probe":0.03,`+edges+`}`)
		below(t, r, "relative_error", 2e-4)
	}
	b.fails("physics.heat-1d", `{"left":{"flux":10}}`, "not defined")
	b.fails("physics.heat-1d", `{"left":{"type":"convection"}}`, "above zero")
	b.fails("physics.heat-1d", `{"left":{"type":"temperature"},"probe":3}`, "inside")
}

func TestHeat2D(t *testing.T) {
	needScipy(t)
	b := newBench(t)
	// NAFEMS T4: 18.25 degC at (0.6, 0.2).
	r := b.run("physics.heat-2d", `{"width":0.6,"height":1,"nx":60,"ny":100,"conductivity":52,"probe_x":0.6,"probe_y":0.2,
		"bottom":{"type":"temperature","temperature":100},"right":{"type":"convection","h":750},"top":{"type":"convection","h":750}}`)
	near(t, r, "probe_temperature", 18.25, 0.1)
	below(t, r, "heat_balance_error", 1e-9)
	f := b.view(r, op.ViewField).Field
	if f.Nx != 60 || len(f.Values) != 6000 || !(f.Values[0] > f.Values[5999]) {
		t.Error("the field must start at the hot bottom row")
	}
	// Laplace on a unit square, top at 100: separation of variables gives
	// sum_odd 400/(n pi) sin(n pi x) sinh(n pi y)/sinh(n pi).
	exact := 0.0
	for n := 1.0; n < 60; n += 2 {
		exact += 400 / (n * math.Pi) * math.Sin(n*math.Pi*0.3) * math.Sinh(n*math.Pi*0.7) / math.Sinh(n*math.Pi)
	}
	fixed := `{"type":"temperature","temperature":0}`
	r = b.run("physics.heat-2d", `{"nx":80,"ny":80,"probe_x":0.3,"probe_y":0.7,"top":{"type":"temperature","temperature":100},"left":`+fixed+`,"right":`+fixed+`,"bottom":`+fixed+`}`)
	near(t, r, "probe_temperature", exact, 0.01)
	// Transient cooling of a bar is the product of two slab solutions.
	mat := `"mode":"transient","conductivity":10,"density":1000,"heat_capacity":1000,"initial":1,"duration":300,`
	slab := func(length, h string) float64 {
		one := b.run("physics.heat-1d", `{`+mat+`"length":`+length+`,"right":{"type":"convection","h":`+h+`}}`)
		return metric(t, one, "exact_probe_temperature")
	}
	r = b.run("physics.heat-2d", `{`+mat+`"width":0.1,"height":0.05,"nx":40,"ny":30,"right":{"type":"convection","h":200},"top":{"type":"convection","h":100}}`)
	near(t, r, "probe_temperature", slab("0.1", "200")*slab("0.05", "100"), 5e-4)
	b.fails("physics.heat-2d", `{"nx":1000,"ny":1000}`, "40,000")
}

func TestMigrators(t *testing.T) {
	scene, err := os.ReadFile("../../../internal/actions/testdata/prototype-project/scenes/quarter-car.scene.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := convertScene(scene)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Quarter-car suspension" || s.Sweep == nil || s.Sweep.Param != "springs[1].c" || s.Sweep.Steps != 5 {
		t.Fatalf("%+v", s)
	}
	b := newBench(t)
	r := b.submit(jobs.FromStudy(b.p, s, jobs.Actor{}))
	if r.Status != jobs.Succeeded || len(r.Children) != 5 {
		t.Fatal(r.Status, r.Error)
	}
	for in, want := range map[string]string{
		`{"tool":"physics2d","params":{"speed":30,"angle":45,"gravity":9.81,"duration":10,"dt":0.02}}`:                                         "physics.projectile",
		`{"tool":"mechanics","params":{"mass":1,"inertia":2,"duration":1,"dt":0.1,"forces":[{"fx":1,"fy":0,"point_x":0,"point_y":0}]}}`:        "physics.planar-bodies",
		`{"tool":"mechanics","params":{"duration":1,"dt":0.1,"bodies":[{"name":"A","mass":1,"inertia":2},{"name":"A","mass":1,"inertia":2}]}}`: "physics.planar-bodies",
	} {
		s, err := convertScene([]byte(in))
		if err != nil || s.Operation != want {
			t.Errorf("%s: %+v %v", in, s, err)
		}
	}
	if s, err := convertScene([]byte(`{"hello":1}`)); s != nil || err != nil {
		t.Error("an unrelated file must be left alone", s, err)
	}
	if _, err := convertScene([]byte(`{"type":"mass-spring","duration":1,"dt":0.01,"masses":[{"name":"m","mass":0}]}`)); err == nil {
		t.Error("an invalid scene must be reported")
	}
}

// TestExamples runs every study of an example project; each must pass its
// own checks.
func TestExamples(t *testing.T) {
	needScipy(t)
	for _, id := range []string{"oscillator", "heat-conduction"} {
		b := newBench(t)
		if err := os.RemoveAll(b.p.Root); err != nil {
			t.Fatal(err)
		}
		if err := examples.Copy(id, b.p.Root); err != nil {
			t.Fatal(err)
		}
		list, err := study.List(b.p)
		if err != nil || len(list) == 0 {
			t.Fatal(list, err)
		}
		for _, item := range list {
			s, err := study.Load(b.p, item.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, err := b.m.Submit(jobs.FromStudy(b.p, s, jobs.Actor{Kind: "person", Via: "test"}))
			if err != nil {
				t.Fatalf("%s: %v", item.ID, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			r, err = b.m.Wait(ctx, b.p, r.ID)
			cancel()
			if err != nil || r.Status != jobs.Succeeded || (len(s.Checks) > 0) != (r.Check == checks.Pass) {
				t.Errorf("%s/%s: %s, checks %q, %+v %+v %v", id, item.ID, r.Status, r.Check, r.Error, r.Checks, err)
			}
			if s.Convergence != nil {
				t.Logf("%s/%s: order %v, extrapolated %v", id, item.ID, r.Metrics["convergence_order"].Value, r.Metrics["extrapolated"].Value)
				if p := float64(r.Metrics["convergence_order"].Value); math.Abs(p-2) > 0.1 {
					t.Errorf("%s/%s: order %g, want 2", id, item.ID, p)
				}
			}
		}
	}
}

// A lightly damped mass driven at resonance takes far longer than this run to
// reach F/(2 z k); the amplitude so far must not pass for the steady one.
func TestUnsteadyAmplitudeWarns(t *testing.T) {
	b := newBench(t)
	scene := `{"duration":%s,"dt":0.01,"masses":[{"name":"m","mass":1}],"springs":[{"a":"wall","b":"m","k":40,"c":%s}],"drive":{"target":"m","amplitude":1,"frequency":1}}`
	r := b.run("physics.mass-spring", fmt.Sprintf(scene, "5", "0.06"))
	if !strings.Contains(strings.Join(r.Warnings, " "), "not steady") {
		t.Errorf("no warning: %q", r.Warnings)
	}
	if r = b.run("physics.mass-spring", fmt.Sprintf(scene, "30", "2")); len(r.Warnings) != 0 {
		t.Errorf("steady run warns: %q", r.Warnings)
	}
}
