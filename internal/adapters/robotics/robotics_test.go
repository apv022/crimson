package robotics_test

// Every test runs the real operation through the job manager and compares the
// result with a closed-form reference. Tolerances are stated beside each and
// come from the order of the integrator or the statistics of the noise.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/apv022/crimson/internal/adapters/physics"
	_ "github.com/apv022/crimson/internal/adapters/robotics"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
)

const g = 9.80665

type (
	obj = map[string]any
	arr = []any
)

// bench is a project with one experiment.
type bench struct{ *optest.Bench }

func open(t *testing.T) *bench { return &bench{optest.New(t)} }

// experiment writes experiments/x.json from parts: the model file's text by
// name, then the fields.
func (b *bench) experiment(model, text string, fields obj) *bench {
	b.T.Helper()
	b.File("models/"+model, text)
	e := obj{"format": "crimson-experiment/1", "title": "Test", "model": obj{"file": "models/" + model}, "world": obj{"gravity": arr{0.0, 0.0, -g}},
		"control": obj{"type": "none"}, "simulation": obj{"duration": "1 s", "timestep": "1 ms", "record_rate": "100 Hz", "seed": 1.0}}
	for k, v := range fields {
		if k == "simulation" || k == "model" || k == "world" {
			for kk, vv := range v.(obj) {
				e[k].(obj)[kk] = vv
			}
			continue
		}
		e[k] = v
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		b.T.Fatal(err)
	}
	b.File("experiments/x.json", string(data))
	return b
}

func (b *bench) simulate(more ...obj) *jobs.Record {
	b.T.Helper()
	return b.Run("robot.simulate", params(more...))
}

func params(more ...obj) obj {
	p := obj{"experiment": "experiments/x.json"}
	for _, m := range more {
		for k, v := range m {
			p[k] = v
		}
	}
	return p
}

func (b *bench) metric(r *jobs.Record, name string) float64 {
	b.T.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		b.T.Fatalf("no metric %s in %v", name, r.Metrics)
	}
	return float64(m.Value)
}

func (b *bench) near(what string, got, want, tol float64) {
	b.T.Helper()
	b.T.Logf("%s: %.9g, reference %.9g, error %.2g (allowed %.2g)", what, got, want, got-want, tol)
	if !(math.Abs(got-want) <= tol) {
		b.T.Errorf("%s = %.12g, want %.12g within %g", what, got, want, tol)
	}
}

func (b *bench) file(r *jobs.Record, name string) []byte {
	b.T.Helper()
	data, err := os.ReadFile(filepath.Join(b.Project.Root, "runs", r.ID, "work", name))
	if err != nil {
		b.T.Fatal(err)
	}
	return data
}

// columns reads telemetry.csv.
func (b *bench) columns(r *jobs.Record) map[string][]float64 {
	b.T.Helper()
	rows, err := csv.NewReader(bytes.NewReader(b.file(r, "telemetry.csv"))).ReadAll()
	if err != nil {
		b.T.Fatal(err)
	}
	out := map[string][]float64{}
	for i, name := range rows[0] {
		col := make([]float64, 0, len(rows))
		for _, row := range rows[1:] {
			f, err := strconv.ParseFloat(row[i], 64)
			if err != nil {
				f = math.NaN()
			}
			col = append(col, f)
		}
		out[name] = col
	}
	return out
}

func (b *bench) column(r *jobs.Record, name string) []float64 {
	b.T.Helper()
	all := b.columns(r)
	c, ok := all[name]
	if !ok {
		names := []string{}
		for n := range all {
			names = append(names, n)
		}
		b.T.Fatalf("no column %q in %q", name, names)
	}
	return c
}

func largest(a []float64, f func(i int) float64) float64 {
	m := 0.0
	for i := range a {
		if e := math.Abs(a[i] - f(i)); !(e <= m) {
			m = e
		}
	}
	return m
}

const inertial = `<inertial><origin xyz="%s"/><mass value="%s"/><inertia ixx="%s" iyy="%s" izz="%s" ixy="0" ixz="0" iyz="0"/></inertial>`

func link(name, com, mass, inertia, more string) string {
	s := strings.NewReplacer().Replace(inertial)
	for _, v := range []string{com, mass, inertia, inertia, inertia} {
		s = strings.Replace(s, "%s", v, 1)
	}
	return `<link name="` + name + `">` + s + more + `</link>`
}

func urdf(parts ...string) string {
	return `<?xml version="1.0"?><robot name="r">` + strings.Join(parts, "\n") + `</robot>`
}

func joint(name, kind, parent, child, origin, axis string) string {
	limit := ""
	if kind != "continuous" && kind != "fixed" {
		limit = `<limit lower="-100" upper="100" effort="1000" velocity="1000"/>`
	}
	return `<joint name="` + name + `" type="` + kind + `"><parent link="` + parent + `"/><child link="` + child + `"/><origin xyz="` + origin + `"/><axis xyz="` + axis + `"/>` + limit + `</joint>`
}

// wheel is a balanced flywheel about z on a fixed base.
func wheel(inertia string) string {
	return urdf(`<link name="base"/>`, link("wheel", "0 0 0", "1", inertia, ""), joint("wheel", "continuous", "base", "wheel", "0 0 0", "0 0 1"))
}

// pendulum swings about y, 1 m long, as a small 1 kg ball.
func pendulum() string {
	return urdf(`<link name="base"/>`, link("bob", "0 0 -1", "1", "4e-5", ""), joint("pivot", "continuous", "base", "bob", "0 0 2", "0 1 0"))
}

var fixed = obj{"fixed_base": true}

// Period 4 sqrt(I/(m g l)) K(sin(a/2)) at an amplitude of 120 degrees, K by the
// arithmetic-geometric mean.
func TestPendulumPeriod(t *testing.T) {
	a := 120 * math.Pi / 180
	x, y := 1.0, math.Cos(a/2)
	for range 40 {
		x, y = (x+y)/2, math.Sqrt(x*y)
	}
	want := 4 * math.Sqrt((1+4e-5)/g) * math.Pi / 2 / x
	for _, c := range []struct {
		integrator string
		tol, drift float64
	}{{"RK4", 1e-8, 1e-8}, {"implicitfast", 1e-5, 2e-2}} {
		b := open(t).experiment("p.urdf", pendulum(), obj{"model": fixed, "initial": obj{"joints": obj{"pivot": "120 deg"}},
			"simulation": obj{"duration": "20 s", "record_rate": "500 Hz", "integrator": c.integrator}})
		r := b.simulate()
		b.near(c.integrator+" period", b.metric(r, "pivot_period"), want, c.tol*want)
		// The swing starts with 1.5 m g l of energy above the bottom.
		b.near(c.integrator+" energy drift", b.metric(r, "mechanical_energy_change"), 0, c.drift)
		// At the bottom the pivot carries m g + m v^2/l.
		b.near(c.integrator+" pivot force", b.metric(r, "peak_pivot_force"), g+2*g*1.5/(1+4e-5), 1e-4*g)
	}
}

// A double pendulum from 120 and -30 degrees for 5 s against another solver:
// physics.linkage, which integrates Lagrange multiplier equations with SciPy's
// DOP853 and is itself tested against the textbook equations.
func TestDoublePendulumAgainstLinkage(t *testing.T) {
	const a1, a2, l1, l2 = 120 * math.Pi / 180, -30 * math.Pi / 180, 1, 0.7
	arms := urdf(`<link name="base"/>`, link("one", "0 0 -1", "2", "1e-9", ""), link("two", "0 0 -0.7", "1", "1e-9", ""),
		joint("first", "continuous", "base", "one", "0 0 0", "0 1 0"), joint("second", "continuous", "one", "two", "0 0 -1", "0 1 0"))
	b := open(t).experiment("double.urdf", arms, obj{"model": fixed, "initial": obj{"joints": obj{"first": -a1, "second": a1 - a2}},
		"simulation": obj{"duration": "5 s", "timestep": "0.5 ms", "integrator": "RK4"}})
	r := b.simulate()
	q1 := -b.metric(r, "final_first_position")
	q2 := q1 - b.metric(r, "final_second_position")
	point := func(name string, mass, x, y float64) obj { return obj{"name": name, "mass": mass, "x": x, "y": y} }
	x, y := l1*math.Sin(a1), -l1*math.Cos(a1)
	ref := b.Run("physics.linkage", obj{"duration": 5.0, "gravity": g,
		"points": arr{obj{"name": "pivot", "fixed": true, "x": 0.0, "y": 0.0}, point("one", 2, x, y), point("two", 1, x+l2*math.Sin(a2), y-l2*math.Cos(a2))},
		"rods":   arr{obj{"a": "pivot", "b": "one"}, obj{"a": "one", "b": "two"}}})
	x, y = l1*math.Sin(q1), -l1*math.Cos(q1)
	b.near("x of the first mass", x, b.metric(ref, "final_x_one"), 1e-5)
	b.near("y of the first mass", y, b.metric(ref, "final_y_one"), 1e-5)
	b.near("x of the second mass", x+l2*math.Sin(q2), b.metric(ref, "final_x_two"), 1e-5)
	b.near("y of the second mass", y-l2*math.Cos(q2), b.metric(ref, "final_y_two"), 1e-5)
}

// A dropped ball: RK4 is exact; the default integrator is first order with the
// known error -g dt t/2.
func TestFreeFall(t *testing.T) {
	ball := urdf(link("ball", "0 0 0", "2", "0.01", ""))
	for integrator, offset := range map[string]float64{"RK4": 0, "implicitfast": -g * 1e-3 / 2} {
		b := open(t).experiment("ball.urdf", ball, obj{"initial": obj{"bodies": obj{"ball": obj{"pos": arr{0.0, 0.0, 10.0}}}}, "simulation": obj{"integrator": integrator}})
		r := b.simulate()
		b.near(integrator+" height", b.metric(r, "final_ball_z"), 10-g/2+offset, 1e-9)
		b.near(integrator+" speed", b.metric(r, "final_ball_speed"), g, 1e-9)
	}
}

// A block on a 30 degree slope, as tilted gravity on level ground.
func TestBlockOnIncline(t *testing.T) {
	a := math.Pi / 6
	box := `<collision><geometry><box size="0.1 0.1 0.04"/></geometry></collision>`
	for _, mu := range []float64{0.2, 0.8} {
		b := open(t).experiment("block.urdf", urdf(link("block", "0 0 0", "1", "0.001", box)), obj{
			"world":   obj{"gravity": arr{g * math.Sin(a), 0.0, -g * math.Cos(a)}, "ground": obj{"friction": mu}},
			"assume":  arr{obj{"body": "block", "friction": mu, "reason": "test"}},
			"initial": obj{"bodies": obj{"block": obj{"pos": arr{0.0, 0.0, 0.02}}}}})
		r := b.simulate()
		x := b.metric(r, "final_block_x")
		if acc := g * (math.Sin(a) - mu*math.Cos(a)); acc > 0 {
			b.near("sliding distance", x, acc/2, 0.005*acc/2)
		} else {
			// Real dry friction holds still. Soft contacts creep; the docs say so.
			b.near("creep in 1 s while stuck", x, 0, 1e-3)
		}
	}
}

func motor(more obj) obj {
	m := obj{"name": "drive", "joint": "wheel", "type": "dc-motor", "resistance": "1.1 ohm", "inductance": "0.4 mH", "torque_constant": "0.068 N*m/A", "gear": 10.0, "voltage": "24 V"}
	for k, v := range more {
		m[k] = v
	}
	return m
}

func hold(commands obj) obj { return obj{"type": "hold", "commands": commands} }

// Voltage step into a motor with a flywheel and viscous friction: the
// closed-form second-order response of current and speed.
func TestMotorStep(t *testing.T) {
	const R, L, k, J, B, V, dt = 1.1, 0.4e-3, 0.68, 0.02, 0.01, 12.0, 1e-3
	b := open(t).experiment("wheel.urdf", wheel("0.02"), obj{"model": fixed, "actuators": arr{motor(obj{"viscous_friction": "0.01 N*m*s/rad"})},
		"control": hold(obj{"drive": 12.0}), "simulation": obj{"duration": "0.5 s", "record_rate": "1 kHz"}})
	r := b.simulate()
	// J w' = k i - B w, L i' = V - R i - k w: poles p1, p2, from rest.
	ws := V * k / (R*B + k*k)
	s, q := (R/L+B/J)/2, (R*B+k*k)/(L*J)
	p1, p2 := -s+math.Sqrt(s*s-q), -s-math.Sqrt(s*s-q)
	speed := func(t float64) float64 { return ws * (1 - (p2*math.Exp(p1*t)-p1*math.Exp(p2*t))/(p2-p1)) }
	accel := func(t float64) float64 { return -ws * p1 * p2 * (math.Exp(p1*t) - math.Exp(p2*t)) / (p2 - p1) }
	c := b.columns(r)
	tt, w, i := c["time [s]"], c["wheel speed [rad/s]"], c["drive current [A]"]
	if len(w) != 501 || len(i) != 501 {
		t.Fatalf("%d speeds, %d currents", len(w), len(i))
	}
	// The step is 2.75 times L/R, and still second order: 1e-3 of the final speed, 1 % of V/R.
	b.near("largest speed error", largest(w, func(n int) float64 { return speed(tt[n]) }), 0, 1e-3*ws)
	b.near("largest current error", largest(i, func(n int) float64 { return (J*accel(tt[n]) + B*speed(tt[n])) / k }), 0, 0.01*V/R)
	end := b.metric(r, "final_drive_current")
	b.near("final speed", b.metric(r, "final_wheel_speed"), speed(0.5), 1e-6*ws)
	b.near("final current", end, (J*accel(0.5)+B*speed(0.5))/k, 1e-5*V/R)
	// Energy drawn = winding loss + work on the joint + energy left in the coil.
	b.near("energy balance", b.metric(r, "drive_electrical_energy"), b.metric(r, "drive_heat")+b.metric(r, "drive_mechanical_energy")+L/2*end*end, 1e-9)
}

// A hoist: a 5 kg carriage on a vertical slide, geared at 100 rad per metre with
// 70 % efficiency. The load resists the motor on the way up and drives it on the
// way down, where the gear loses power too.
func TestGearBothWays(t *testing.T) {
	const R, k, eff, F = 1.1, 6.8, 0.7, 5 * g
	hoist := urdf(`<link name="base"/>`, link("carriage", "0 0 0", "5", "0.01", ""), joint("lift", "prismatic", "base", "carriage", "0 0 0", "0 0 1"))
	for volts, want := range map[float64]float64{
		12: (12 - R*F/(eff*k)) / k, // F = eff k i, V = R i + k v
		0:  -R * F * eff / (k * k), // F = k i/eff, 0 = R i + k v
	} {
		b := open(t).experiment("hoist.urdf", hoist, obj{"model": fixed, "actuators": arr{obj{"name": "winch", "joint": "lift", "type": "dc-motor", "resistance": "1.1 ohm",
			"torque_constant": "0.068 N*m/A", "gear": 100.0, "efficiency": eff, "voltage": "24 V"}}, "control": hold(obj{"winch": volts}), "simulation": obj{"duration": "4 s"}})
		r := b.simulate()
		b.near("speed of the hoist", b.metric(r, "final_lift_speed"), want, 1e-6*math.Abs(want))
		supply, heat, work, gear := b.metric(r, "winch_electrical_energy"), b.metric(r, "winch_heat"), b.metric(r, "winch_mechanical_energy"), b.metric(r, "winch_gear_loss")
		b.near("energy balance", supply, heat+work+gear, 1e-9)
		share := gear / (supply - heat) // up: of what the motor gives
		if volts == 0 {
			share = gear / -work // down: of what the load gives
		}
		b.near("share lost in the gear", share, 1-eff, 5e-3)
		b.near("work against gravity", b.metric(r, "mechanical_energy_change"), work, 1e-2*math.Abs(work))
	}
}

// A motor against an immovable load: constant current, so the winding follows
// T = Ta + Rth i^2 R (1 - exp(-t/(Rth C))).
func TestMotorHeat(t *testing.T) {
	heat := obj{"resistance": "4 K/W", "capacitance": "0.5 J/K", "ambient": "25 degC", "max": "60 degC"}
	stuck := func(m obj) *bench {
		return open(t).experiment("wheel.urdf", wheel("1e7"), obj{"model": fixed, "actuators": arr{motor(m)}, "control": hold(obj{"drive": 12.0}), "simulation": obj{"duration": "20 s"}})
	}
	heat["copper_tempco"] = 0.0
	b := stuck(obj{"thermal": heat, "current_limit": "5 A", "efficiency": 0.8})
	r := b.simulate()
	tt := b.column(r, "time [s]")
	rise := 4 * 25 * 1.1
	b.near("largest temperature error", largest(b.column(r, "drive temperature [degC]"), func(n int) float64 { return 25 + rise*(1-math.Exp(-tt[n]/2)) }), 0, 5e-4*rise)
	b.near("limited current", b.metric(r, "peak_drive_current"), 5, 1e-12)
	b.near("stall torque", b.metric(r, "peak_drive_drive_torque"), 0.8*0.68*5, 1e-9)
	if !strings.Contains(strings.Join(r.Warnings, "\n"), "above its limit of 60") {
		t.Errorf("no warning about the temperature: %q", r.Warnings)
	}

	// With copper's temperature coefficient the end point solves a quadratic:
	// (T - Ta) R0 (1 + a (T - 20)) = Rth V^2.
	heat["copper_tempco"] = 0.00393
	b = stuck(obj{"thermal": heat})
	r = b.simulate(obj{"overrides": arr{obj{"name": "control.commands.drive", "value": 6.0}, obj{"name": "simulation.duration", "value": "40 s"}}})
	const a = 0.00393
	k := 4 * 36 / 1.1
	p, q := 1-20*a-25*a, -25*(1-20*a)-k
	b.near("temperature with a rising resistance", b.metric(r, "final_drive_temperature"), (-p+math.Sqrt(p*p-4*a*q))/(2*a), 1e-3)
}

func quad(sensors ...any) obj {
	var rotors arr
	for i, c := range [][3]float64{{1, 1, 1}, {-1, 1, -1}, {-1, -1, 1}, {1, -1, -1}} {
		rotors = append(rotors, obj{"name": "r" + strconv.Itoa(i), "type": "rotor", "body": "quad", "pos": arr{0.2 * c[0], 0.2 * c[1], 0.05}, "axis": arr{0.0, 0.0, 1.0},
			"thrust_coefficient": "1e-5 N*s^2", "torque_coefficient": "2e-7 N*m*s^2", "spin": c[2], "max_speed": "1500 rad/s", "time_constant": "50 ms"})
	}
	return obj{"actuators": rotors, "sensors": sensors, "initial": obj{"bodies": obj{"quad": obj{"pos": arr{0.0, 0.0, 5.0}}}}, "simulation": obj{"duration": "2 s", "integrator": "RK4"}}
}

func quadModel() string { return urdf(link("quad", "0 0 0", "1.2", "0.01", "")) }

// Four rotors commanded to sqrt(m g/(4 kT)) from standstill. The thrust builds up
// as (1 - exp(-t/T))^2, so the height has a closed form, and afterwards the sink
// speed stays at 3/2 g T.
func TestRotorHover(t *testing.T) {
	const tau = 0.05
	w := math.Sqrt(1.2 * g / (4 * 1e-5))
	e := quad()
	e["control"] = hold(obj{"r0": w, "r1": w, "r2": w, "r3": w})
	b := open(t).experiment("quad.urdf", quadModel(), e)
	r := b.simulate()
	tt := b.column(r, "time [s]")
	z := func(n int) float64 {
		t := tt[n]
		x := math.Exp(-t / tau)
		return 5 + g*(-2*(tau*tau*x+tau*t-tau*tau)+tau*tau/4*x*x+tau/2*t-tau*tau/4)
	}
	b.near("largest height error", largest(b.column(r, "quad z [m]"), z), 0, 2e-6)
	b.near("thrust of a rotor", b.metric(r, "peak_r0_thrust"), 1.2*g/4, 1e-9)
	b.near("sink speed", b.metric(r, "final_quad_speed"), 1.5*g*tau, 1e-6)
	b.near("yaw", b.column(r, "quad yaw [rad]")[len(tt)-1], 0, 1e-9)

	// One rotor with spin +1 turns the body the other way, with kQ w^2 about z.
	e["control"] = hold(obj{"r0": 100.0, "r2": 100.0})
	e["simulation"] = obj{"duration": "1 s", "integrator": "RK4"}
	b = open(t).experiment("quad.urdf", quadModel(), e)
	r = b.simulate()
	// Same build-up: angle = -(2 kQ w^2/I) (t^2/2 + the lag terms).
	lag := 0.5 - 2*(tau*tau*math.Exp(-1/tau)+tau-tau*tau) + tau*tau/4*math.Exp(-2/tau) + tau/2 - tau*tau/4
	yaw := b.column(r, "quad yaw [rad]")
	b.near("yaw by the reaction torque", yaw[len(yaw)-1], -2*2e-7*1e4/0.01*lag, 1e-6)
}

// Ranges to a wall whose face is at x = 3, and a box only on the left.
func TestRangeSensors(t *testing.T) {
	post := urdf(`<link name="base"/>`, link("head", "0 0 0", "1", "0.01", `<collision><geometry><sphere radius="0.05"/></geometry></collision>`), joint("turn", "continuous", "base", "head", "0 0 1", "0 0 1"))
	scene := func(more obj) obj {
		lidar := obj{"name": "lidar", "type": "lidar", "body": "head", "pos": arr{0.0, 0.0, 0.0}, "rays": 181.0, "fov": "180 deg", "min_range": "0.1 m", "max_range": "10 m", "rate": "100 Hz"}
		depth := obj{"name": "cam", "type": "depth", "body": "head", "pos": arr{0.0, 0.0, 0.0}, "rpy": arr{0.0, 0.0, 0.0}, "width": 40.0, "height": 30.0, "fovy": "60 deg", "max_range": "10 m", "rate": "10 Hz"}
		for k, v := range more {
			lidar[k] = v
		}
		return obj{"model": fixed, "sensors": arr{lidar, depth}, "world": obj{"objects": arr{
			obj{"name": "wall", "type": "box", "size": arr{0.2, 8.0, 4.0}, "pos": arr{3.1, 0.0, 1.0}, "fixed": true, "friction": 0.5},
			obj{"name": "left", "type": "box", "size": arr{0.5, 0.5, 4.0}, "pos": arr{0.0, 1.25, 1.0}, "fixed": true, "friction": 0.5}}}}
	}
	b := open(t).experiment("post.urdf", post, scene(nil))
	r := b.simulate()
	v := b.View(r, "scene", "Motion").Scene
	if len(v.Rays) != 1 || len(v.Images) != 1 {
		t.Fatalf("%d ray sets, %d cameras", len(v.Rays), len(v.Images))
	}
	worst, n := 0.0, 0
	for k := 0; k < v.Rays[0].Index[1]; k++ {
		s := v.Rays[0].Segments[6*k : 6*k+6]
		dx, dy := float64(s[3]-s[0]), float64(s[4]-s[1])
		angle := math.Atan2(dy, dx)
		if x := 3 * math.Tan(angle); v.Rays[0].Hit[k] == 1 && math.Abs(angle) < 0.7 && x < 1 {
			worst = max(worst, math.Abs(math.Hypot(dx, dy)-3/math.Cos(angle)))
			n++
		}
	}
	if n < 20 {
		t.Fatalf("only %d rays on the wall", n)
	}
	b.near("largest range error on the wall", worst, 0, 2e-4) // the scene keeps 4 decimals
	b.near("nearest: the box on the left", last(b.column(r, "sensor lidar nearest [m]")), 1, 1e-9)
	b.near("camera depth of the wall", last(b.column(r, "sensor cam nearest [m]")), 3, 1e-9)
	img := v.Images[0]
	if img.Width != 40 || img.Height != 30 || math.Abs(float64(img.Data[0][40*15+20])-3./10*255) > 0.6 {
		t.Errorf("image %dx%d, middle %d", img.Width, img.Height, img.Data[0][40*15+20])
	}

	// Noise: the RMS over 100 scans of about 130 hits is within 3 % of sigma.
	b = open(t).experiment("post.urdf", post, scene(obj{"noise": "2 cm", "dropout": 0.1}))
	r = b.simulate()
	b.near("lidar noise", b.metric(r, "lidar_rms_error"), 0.02, 0.03*0.02)
}

func last(a []float64) float64 { return a[len(a)-1] }

// A slowly turning wheel: the error stays within half a count and its RMS is a
// count over sqrt(12).
func TestEncoder(t *testing.T) {
	b := open(t).experiment("wheel.urdf", wheel("0.02"), obj{"model": fixed, "actuators": arr{motor(obj{"viscous_friction": "0.01 N*m*s/rad"})}, "control": hold(obj{"drive": 1.0}),
		"sensors": arr{obj{"name": "enc", "type": "encoder", "joint": "wheel", "counts_per_rev": 1000.0}}, "simulation": obj{"duration": "3 s", "record_rate": "1 kHz"}})
	r := b.simulate()
	step := 2 * math.Pi / 1000
	c := b.columns(r)
	q := c["wheel [rad]"]
	e := largest(c["sensor enc [rad]"], func(n int) float64 { return q[n] })
	if e > step/2*(1+1e-9) || e < 0.49*step {
		t.Errorf("largest error %g, want just under %g", e, step/2)
	}
	b.near("RMS error", b.metric(r, "enc_rms_error"), step/math.Sqrt(12), 0.05*step/math.Sqrt(12))
	for _, v := range c["sensor enc [rad]"] {
		if n := v / step; math.Abs(n-math.Round(n)) > 1e-6 {
			t.Fatalf("%g is not a whole number of counts", v)
		}
	}
}

// An IMU at rest reads +g upwards plus its bias; on a spinning wheel it reads
// the centripetal acceleration.
func TestIMU(t *testing.T) {
	box := `<collision><geometry><box size="0.1 0.1 0.1"/></geometry></collision>`
	b := open(t).experiment("box.urdf", urdf(link("box", "0 0 0", "1", "0.002", box)), obj{
		"world": obj{"ground": obj{"friction": 0.5}}, "assume": arr{obj{"body": "box", "friction": 0.5, "reason": "test"}},
		"initial":    obj{"bodies": obj{"box": obj{"pos": arr{0.0, 0.0, 0.05}}}},
		"sensors":    arr{obj{"name": "imu", "type": "imu", "body": "box", "pos": arr{0.0, 0.0, 0.0}, "accel_noise": "0.05 m/s^2", "gyro_noise": "0.01 rad/s", "accel_bias": "0.2 m/s^2"}},
		"simulation": obj{"duration": "4 s", "record_rate": "1 kHz"}})
	r := b.simulate()
	mean := func(name string) float64 {
		s, c := 0.0, b.column(r, name)
		c = c[1000:]
		for _, v := range c {
			s += v
		}
		return s / float64(len(c))
	}
	// 3000 samples: five standard errors of the mean.
	b.near("accelerometer z at rest", mean("sensor imu accel z [m/s^2]"), g+0.2, 5*0.05/math.Sqrt(3000))
	b.near("accelerometer x at rest", mean("sensor imu accel x [m/s^2]"), 0.2, 5*0.05/math.Sqrt(3000))
	b.near("gyro z at rest", mean("sensor imu gyro z [rad/s]"), 0, 5*0.01/math.Sqrt(3000))

	b = open(t).experiment("wheel.urdf", wheel("0.02"), obj{"model": fixed, "actuators": arr{motor(obj{"viscous_friction": "0.01 N*m*s/rad"})}, "control": hold(obj{"drive": 6.0}),
		"sensors": arr{obj{"name": "imu", "type": "imu", "body": "wheel", "pos": arr{0.1, 0.0, 0.0}}}})
	r = b.simulate()
	w := b.metric(r, "final_wheel_speed")
	b.near("gyro on the wheel", last(b.column(r, "sensor imu gyro z [rad/s]")), w, 1e-9*w)
	b.near("centripetal acceleration", last(b.column(r, "sensor imu accel x [m/s^2]")), -w*w*0.1, 1e-6*w*w)
	b.near("gravity on the wheel", last(b.column(r, "sensor imu accel z [m/s^2]")), g, 1e-9)
}

// A 2 kg arm held level: the support carries m g and m g l.
func TestForceTorque(t *testing.T) {
	arm := urdf(`<link name="base"/>`, link("arm", "0.3 0 0", "2", "0.01", ""), joint("hinge", "continuous", "base", "arm", "0 0 1", "0 1 0"))
	b := open(t).experiment("arm.urdf", arm, obj{"model": fixed, "actuators": arr{obj{"name": "servo", "joint": "hinge", "type": "torque", "limit": "50 N*m"}},
		"sensors": arr{obj{"name": "ft", "type": "force-torque", "body": "arm"}, obj{"name": "enc", "type": "encoder", "joint": "hinge", "counts_per_rev": 1e6}},
		"control": obj{"type": "hold", "kp": 400.0, "ki": 2000.0, "kd": 20.0}, "simulation": obj{"duration": "4 s"}})
	r := b.simulate()
	// The held angle is good to one count, so cosines are exact to 1e-9.
	b.near("support force z", last(b.column(r, "sensor ft Fz [N]")), 2*g, 2e-3)
	b.near("support moment y", last(b.column(r, "sensor ft My [N*m]")), -2*g*0.3, 2e-2)
	b.near("drive torque", last(b.column(r, "servo torque [N*m]")), -2*g*0.3, 2e-2)
	b.near("angle", b.metric(r, "final_hinge_position"), 0, 1e-4)
}

func noisy() obj {
	w := math.Sqrt(1.2 * g / (4 * 1e-5))
	e := quad(obj{"name": "imu", "type": "imu", "body": "quad", "pos": arr{0.0, 0.0, 0.0}, "gyro_noise": "0.01 rad/s", "accel_noise": "0.1 m/s^2"},
		obj{"name": "gps", "type": "gps", "body": "quad", "noise": "0.5 m", "vertical_noise": "1 m", "rate": "10 Hz"},
		obj{"name": "alt", "type": "barometer", "body": "quad", "noise": "0.2 m", "bias": "0.5 m", "rate": "50 Hz"})
	e["control"] = hold(obj{"r0": w, "r1": w, "r2": w, "r3": w})
	return e
}

// The same inputs and seed give the same bytes; another seed gives other noise
// but the same motion.
func TestDeterminism(t *testing.T) {
	b := open(t).experiment("quad.urdf", quadModel(), noisy())
	one, two, other := b.simulate(), b.simulate(), b.simulate(obj{"seed": 2.0})
	if !bytes.Equal(b.file(one, "telemetry.csv"), b.file(two, "telemetry.csv")) {
		t.Error("two runs with the same seed differ")
	}
	for name, m := range one.Metrics {
		if name != "wall_time" && name != "real_time_factor" && m.Value != two.Metrics[name].Value {
			t.Errorf("%s: %v then %v", name, m.Value, two.Metrics[name].Value)
		}
	}
	if bytes.Equal(b.file(one, "telemetry.csv"), b.file(other, "telemetry.csv")) {
		t.Error("another seed gives the same noise")
	}
	b.near("height with another seed", b.metric(other, "final_quad_z"), b.metric(one, "final_quad_z"), 0)
}

// The scene is consistent: every list has the length that its frames need.
func TestScene(t *testing.T) {
	b := open(t).experiment("quad.urdf", quadModel(), noisy())
	r := b.simulate(obj{"duration": 40.0}) // 4001 records, more than the scene keeps
	s := b.View(r, "scene", "Motion").Scene
	n := len(s.Time)
	if n < 700 || n > 1502 || math.Abs(float64(s.Time[n-1])-40) > 1e-9 {
		t.Errorf("%d frames up to %v s", n, s.Time[n-1])
	}
	for _, body := range s.Bodies {
		if k := len(body.Pos) / 3; k != 1 && k != n || len(body.Quat) != 4*k {
			t.Errorf("%s: %d positions, %d rotations, %d frames", body.Name, k, len(body.Quat)/4, n)
		}
		if body.Name == "quad" && (body.Mass != 1.2 || body.Info["mass"] == "") {
			t.Errorf("quad: mass %v, info %v", body.Mass, body.Info)
		}
	}
	if s.Contacts != nil && len(s.Contacts.Index) != n+1 {
		t.Errorf("%d contact indexes", len(s.Contacts.Index))
	}
	samples, _, err := jobs.Telemetry(b.Project, r.ID, 0, 10)
	if err != nil || len(samples) == 0 || !strings.Contains(string(samples[0]), `"quad.z"`) {
		t.Errorf("telemetry %s, %v", samples, err)
	}
}

func TestUnstable(t *testing.T) {
	b := open(t).experiment("wheel.urdf", wheel("0.001"), obj{"model": fixed, "actuators": arr{obj{"name": "servo", "joint": "wheel", "type": "torque", "limit": "1e9 N*m"}},
		"sensors": arr{obj{"name": "enc", "type": "encoder", "joint": "wheel", "counts_per_rev": 100.0}}, "initial": obj{"joints": obj{"wheel": 1.0}},
		"control": obj{"type": "hold", "targets": obj{"wheel": 0.0}, "kp": 1e6, "kd": 1e5}})
	b.Fail("robot.simulate", params(), "became unstable at t = ")
}

func TestCancel(t *testing.T) {
	b := open(t).experiment("p.urdf", pendulum(), obj{"model": fixed, "initial": obj{"joints": obj{"pivot": "30 deg"}}})
	r := b.Submit("robot.simulate", params(obj{"duration": 30000.0}))
	deadline := time.Now().Add(time.Minute)
	for {
		if s, _, _ := jobs.Telemetry(b.Project, r.ID, 0, 1); len(s) > 0 {
			break // it is stepping
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(50 * time.Millisecond)
	}
	start := time.Now()
	if err := b.Manager.Cancel(b.Project, r.ID); err != nil {
		t.Fatal(err)
	}
	if r = b.Wait(r.ID); r.Status != jobs.Cancelled || time.Since(start) > 15*time.Second {
		t.Errorf("%s after %v", r.Status, time.Since(start))
	}
}

const ownController = `
import numpy as np

class Controller:
    def __init__(self, ctx):
        self.ctx = ctx
        assert ctx.encoder_of("pivot") == "enc" and ctx.actuator_of("pivot") == "servo"

    def update(self, t, obs):
        q = obs["enc"]
        tau = self.ctx.inverse_dynamics({"pivot": q}, {"pivot": 0.3}, {"pivot": 2.0})["pivot"]
        want = 1 * 9.80665 * 1 * np.sin(q) + (1 + 4e-5) * 2.0
        self.gap = abs(tau - want)
        jp, _ = self.ctx.jacobian("bob", [np.sin(-q), 0, 2 - np.cos(q)])
        self.arm = np.linalg.norm(jp[:, self.ctx.joints["pivot"].dof])
        self.ctx.log("gap", self.gap, "N*m", "Own signals")
        return {"servo": tau}

    def finish(self, out):
        out.metric("dynamics_gap", self.gap, "N*m", "")
        out.metric("lever", self.arm, "m", "")
        com, inertia = self.ctx.inertia("bob")
        out.metric("com_z", com[2], "m", "")
`

// A project's Python runs only in robot.simulate-code, and the helpers agree
// with the pendulum's equation m g l sin(q) + I q”.
func TestOwnController(t *testing.T) {
	o, _ := op.Get("robot.simulate-code")
	if s, _ := op.Get("robot.simulate"); o.Spec().Risk != op.Code || s.Spec().Risk != op.Safe {
		t.Fatal("the risks are wrong")
	}
	setup := func(source string, control obj) *bench {
		c := obj{"type": "python", "file": "control/mine.py"}
		for k, v := range control {
			c[k] = v
		}
		b := open(t)
		b.File("control/mine.py", source)
		return b.experiment("p.urdf", pendulum(), obj{"model": fixed, "initial": obj{"joints": obj{"pivot": "30 deg"}}, "control": c,
			"actuators": arr{obj{"name": "servo", "joint": "pivot", "type": "torque", "limit": "500 N*m"}},
			"sensors":   arr{obj{"name": "enc", "type": "encoder", "joint": "pivot", "counts_per_rev": 1e7}}})
	}
	b := setup(ownController, nil)
	b.Fail("robot.simulate", params(), "use robot.simulate-code")
	r := b.Run("robot.simulate-code", params())
	b.near("inverse dynamics", b.metric(r, "dynamics_gap"), 0, 1e-9)
	b.near("jacobian", b.metric(r, "lever"), 1, 1e-5)
	b.near("centre of mass", b.metric(r, "com_z"), -1, 1e-12)
	// Commanded to an acceleration of 2 rad/s^2, one step of 1 ms late at most.
	b.near("speed after 1 s", b.metric(r, "final_pivot_speed"), 2, 5e-3)

	bad := strings.Replace(ownController, `q = obs["enc"]`, `q = obs["nothing"]`, 1)
	setup(bad, nil).Fail("robot.simulate-code", params(), "control/mine.py, line 10: KeyError")
	peek := strings.Replace(ownController, `q = obs["enc"]`, `q = obs["truth"].q("pivot")`, 1)
	setup(peek, nil).Fail("robot.simulate-code", params(), `"state": "truth"`)
	b = setup(peek, obj{"state": "truth"})
	r = b.Run("robot.simulate-code", params())
	if !strings.Contains(strings.Join(r.Assumptions, "\n"), "perfect state estimation") {
		t.Errorf("the use of the truth is not declared: %q", r.Assumptions)
	}
	setup("import os\nclass Controller:\n    def __init__(self, ctx): pass\n    def update(self, t, obs): return {'servo': float('nan')}\n", nil).Fail("robot.simulate-code", params(), "is nan")
}

func TestOverrides(t *testing.T) {
	b := open(t).experiment("wheel.urdf", wheel("0.02"), obj{"model": fixed, "actuators": arr{motor(nil)}, "control": hold(obj{"drive": 12.0})})
	r := b.simulate(obj{"duration": "2 s", "timestep": "0.5 ms", "overrides": arr{obj{"name": "control.commands.drive", "value": 6.0}, obj{"name": "actuators.drive.gear", "value": 5.0}}})
	// No friction: the wheel ends at V/(kT G).
	b.near("free speed", b.metric(r, "final_wheel_speed"), 6/(0.068*5), 1e-4*6/(0.068*5))
	b.near("steps", b.metric(r, "time_steps"), 4000, 0)
	b.Fail("robot.simulate", params(obj{"overrides": arr{obj{"name": "control.commands.nothing.deep", "value": 1.0}}}), "nothing")
	b.Fail("robot.simulate", params(obj{"duration": 1e9}), "more than 50 million")
}
