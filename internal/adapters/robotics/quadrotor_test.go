package robotics_test

// The quadrotor controller, its estimator, the rotors and the air, each against
// a closed form or the linear design.

import (
	"bytes"
	"math"
	"math/cmplx"
	"strings"
	"testing"
)

const (
	flyMass = 1.2
	flyKT   = 1e-5 // of quad() in robotics_test.go
	flyKQ   = 2e-7
)

func hoverSpeed() float64 { return math.Sqrt(flyMass * g / (4 * flyKT)) }

// flight is the quad of robotics_test.go with the built-in controller and the
// sensors of a small indoor vehicle, starting in the air.
func flight(control obj) obj {
	e := quad(
		obj{"name": "imu", "type": "imu", "body": "quad", "pos": arr{0.0, 0.0, 0.01}, "gyro_noise": "0.0014 rad/s", "accel_noise": "0.06 m/s^2", "gyro_bias": "0.0175 rad/s", "accel_bias": "0.1 m/s^2"},
		obj{"name": "uwb", "type": "gps", "body": "quad", "pos": arr{0.0, 0.0, 0.02}, "noise": "5 cm", "vertical_noise": "10 cm", "rate": "20 Hz"},
		obj{"name": "baro", "type": "barometer", "body": "quad", "pos": arr{0.0, 0.0, 0.0}, "noise": "10 cm", "bias": "50 cm", "rate": "50 Hz"})
	c := obj{"type": "quadrotor", "rate": "500 Hz", "state": "sensors", "waypoints": arr{arr{0.0, 0.0, 1.0}}, "hold": "1 s", "max_speed": "1 m/s", "max_accel": "1.5 m/s^2", "max_tilt": "25 deg",
		"position_bandwidth": 1.8, "attitude_bandwidth": 8.0, "rate_bandwidth": 22.0, "integral": 0.5, "calibrate": "1 s", "settle": "5 s"}
	for k, v := range control {
		c[k] = v
	}
	e["control"] = c
	for _, a := range e["actuators"].(arr) {
		a.(obj)["time_constant"] = "= lag"
	}
	e["parameters"] = obj{"lag": "30 ms"}
	e["world"] = obj{"ground": obj{"friction": 0.8}}
	e["initial"] = obj{"bodies": obj{"quad": obj{"pos": arr{0.0, 0.0, 0.05}}}}
	e["simulation"] = obj{"duration": "15 s", "integrator": "implicitfast", "timestep": "1 ms"}
	return e
}

// flyer stands on a plate, 0.05 m high.
func flyer() string {
	return urdf(link("quad", "0 0 0", "1.2", "0.01", `<collision><geometry><box size="0.3 0.3 0.1"/></geometry></collision>`))
}

func fly(t *testing.T, control, more obj) *bench {
	e := flight(control)
	for k, v := range more {
		if k == "simulation" {
			for kk, vv := range v.(obj) {
				e[k].(obj)[kk] = vv
			}
			continue
		}
		e[k] = v
	}
	return open(t).experiment("quad.urdf", flyer(), e)
}

func change(name string, value any) obj { return obj{"name": name, "value": value} }

// A step of the command: the speed follows w (1 - exp(-t/T)) up, and the same
// exponential down again from where it was.
func TestRotorLag(t *testing.T) {
	const tau, w = 0.05, 700.0
	e := quad()
	e["control"] = hold(obj{"r0": w, "r1": w, "r2": w, "r3": w})
	e["simulation"] = obj{"duration": "0.4 s", "record_rate": "1 kHz", "integrator": "implicitfast"}
	b := open(t).experiment("quad.urdf", quadModel(), e)
	r := b.simulate()
	c := b.columns(r)
	tt := c["time [s]"]
	speed := func(n int) float64 { return w * (1 - math.Exp(-tt[n]/tau)) }
	b.near("largest speed error", largest(c["r0 speed [rad/s]"], speed), 0, 1e-9*w)
	// The thrust in the file is the mean over the step that starts at t: half a step ahead to second order.
	thrust := func(n int) float64 {
		s := w * (1 - math.Exp(-(tt[n]+0.5e-3)/tau))
		return flyKT * s * s
	}
	b.near("largest thrust error", largest(c["r0 thrust [N]"], thrust), 0, 1e-4*flyKT*w*w)
}

// On the true state the vehicle hovers at sqrt(m g/(4 kT)) exactly, although it
// believes that it is 10 % too heavy, and gives 4 kQ w^3 to the air.
func TestHoverSpeed(t *testing.T) {
	b := fly(t, obj{"state": "truth", "mass_error": 0.1}, obj{"simulation": obj{"duration": "25 s"}})
	r := b.simulate()
	w := hoverSpeed()
	b.near("rotor speed", b.metric(r, "hover_rotor_speed"), w, 1e-5*w)
	b.near("power", b.metric(r, "hover_power"), 4*flyKQ*w*w*w, 3e-5*4*flyKQ*w*w*w)
	b.near("place", b.metric(r, "hover_offset"), 0, 1e-4) // the slowest mode has decayed as exp(-0.51 t) for 18 s
	b.near("saturated", b.metric(r, "saturated"), 0, 0)
	if !strings.Contains(strings.Join(r.Assumptions, "\n"), "perfect state estimation") {
		t.Errorf("the use of the truth is not declared: %q", r.Assumptions)
	}
}

// Two rotors faster and two slower than hover: yaw at -2 kQ (w1^2 - w2^2)/Izz,
// and a climb with (T - m g)/m.
func TestYawFromSpeedDifference(t *testing.T) {
	const fast, slow, tau = 900.0, 400.0, 0.05
	e := quad()
	e["control"] = hold(obj{"r0": fast, "r2": fast, "r1": slow, "r3": slow})
	b := open(t).experiment("quad.urdf", quadModel(), e) // 2 s
	r := b.simulate()
	a := -2 * flyKQ * (fast*fast - slow*slow) / 0.01
	// Spin-up takes 2 T - T/2 of full torque away.
	b.near("yaw acceleration", b.metric(r, "final_quad_yaw_acceleration"), a, 1e-8*math.Abs(a))
	b.near("yaw rate", b.metric(r, "final_quad_yaw_rate"), a*(2-1.5*tau), 1e-6*math.Abs(a))
	b.near("climb", b.metric(r, "final_quad_vertical_acceleration"), 2*flyKT*(fast*fast+slow*slow)/flyMass-g, 1e-8)
}

// roots of a polynomial, highest power first.
func roots(c ...float64) []complex128 {
	n := len(c) - 1
	z := make([]complex128, n)
	for i := range z {
		z[i] = cmplx.Rect(20, 2*math.Pi*float64(i)/float64(n)+0.4)
	}
	for range 5000 {
		for i := range z {
			p := complex(0, 0)
			for _, a := range c {
				p = p*z[i] + complex(a/c[0], 0)
			}
			for j := range z {
				if j != i {
					p /= z[i] - z[j]
				}
			}
			z[i] -= p
		}
	}
	return z
}

// A step in roll against 1/(T s^3 + s^2 + wr s + wr wa), by partial fractions.
// With 2 kHz and 0.5 ms the answer is 0.25 ms late on average: at the steepest 7
// steps/s that is 0.2 %, and the sine of the 2 degrees adds 0.02 %.
func TestAttitudeStep(t *testing.T) {
	const wa, wr = 8.0, 22.0
	for lag, text := range map[float64]string{0.03: "30 ms", 0.08: "80 ms"} {
		b := fly(t, obj{"state": "truth", "rate": "2 kHz", "attitude_steps": arr{obj{"at": "8 s", "roll": "2 deg"}}},
			obj{"simulation": obj{"duration": "9.5 s", "timestep": "0.5 ms", "record_rate": "500 Hz"}})
		r := b.simulate(obj{"overrides": arr{change("parameters.lag", text)}})
		z := roots(lag, 1, wr, wr*wa)
		want := func(s float64) float64 {
			y := complex(1, 0)
			for _, p := range z {
				y += complex(wr*wa, 0) / (p * (complex(3*lag, 0)*p*p + 2*p + complex(wr, 0))) * cmplx.Exp(p*complex(s, 0))
			}
			return real(y)
		}
		c := b.columns(r)
		tt, step := c["time [s]"], 2*math.Pi/180
		worst, top := 0.0, 0.0
		for i, q := range c["quad roll [rad]"] {
			if s := tt[i] - 8; s >= 0 {
				worst = max(worst, math.Abs(q/step-want(s)))
				top = max(top, want(s))
			}
		}
		b.near("largest difference with a lag of "+text, worst, 0, 5e-3)
		b.near("the controller's own comparison", b.metric(r, "linear_step_error"), worst, 1e-3)
		b.near("overshoot", b.metric(r, "step_overshoot"), top-1, 5e-3)
	}
}

// Small motions of the position loop grow or die as the slowest oscillating
// root of s^3 (T s^3 + s^2 + wr s + wr wa) + wr wa (2 wp s^2 + wp^2 s + ki wp^2)
// says; the lag limit lies between the two cases. The growth comes from fitting
// q(n+1) = a q(n) + b q(n-1) to the pitch: b = -exp(2 s h).
func TestSlowRotorsLoseControl(t *testing.T) {
	const wa, wr, wp, ki, k = 8.0, 22.0, 1.8, 0.5, 8.0 * 22.0
	for lag, text := range map[float64]string{0.1: "100 ms", 0.11: "110 ms"} {
		// A move of 1 cm is the disturbance.
		b := fly(t, obj{"state": "truth", "rate": "2 kHz", "max_accel": "0.2 m/s^2", "hold": "2 s", "waypoints": arr{arr{0.0, 0.0, 1.0}, arr{0.01, 0.0, 1.0}}},
			obj{"simulation": obj{"duration": "15 s", "timestep": "0.5 ms", "record_rate": "100 Hz"}})
		r := b.simulate(obj{"overrides": arr{change("parameters.lag", text)}})
		best := complex(-1e9, 0)
		for _, z := range roots(lag, 1, wr, k, 2*wp*k, wp*wp*k, ki*wp*wp*k) {
			if imag(z) > 5 && real(z) > real(best) {
				best = z
			}
		}
		var xx, xy, yy, xq, yq float64
		c := b.columns(r)
		q, tt := c["quad pitch [rad]"], c["time [s]"]
		for i := 2; i < len(q); i++ {
			if tt[i] > 10 {
				x, y := q[i-1], q[i-2]
				xx, xy, yy, xq, yq = xx+x*x, xy+x*y, yy+y*y, xq+x*q[i], yq+y*q[i]
			}
		}
		det := xx*yy - xy*xy
		a1, a2 := (xq*yy-yq*xy)/det, (yq*xx-xq*xy)/det
		growth := math.Log(-a2) / 2 / 0.01
		freq := math.Acos(a1/2/math.Sqrt(-a2)) / 0.01
		// Commands that are 0.25 ms old on average add 0.02 1/s; 0.03 leaves room for the slow mode in the fit.
		b.near("growth with a lag of "+text, growth, real(best), 0.03)
		b.near("frequency", freq, imag(best), 0.005*imag(best))
		b.near("the controller's own poles", b.metric(r, "position_growth"), max(real(best), -0.51391), 1e-3)
		if warned := strings.Contains(strings.Join(r.Warnings, "\n"), "linear design is unstable"); warned != (real(best) > 0) {
			t.Errorf("growth %g, warnings %q", real(best), r.Warnings)
		}
	}
}

func square(control obj) obj {
	c := obj{"waypoints": arr{arr{0.0, 0.0, 1.0}, arr{1.5, 0.0, 1.0}, arr{1.5, 1.0, 1.4}, arr{0.0, 0.0, 1.0}}, "hold": "1.5 s", "land": true, "land_speed": "0.3 m/s", "settle": "1 s"}
	for k, v := range control {
		c[k] = v
	}
	return c
}

// A flight on sensors alone, with the imu off the middle: it goes where it was
// told, the filter's own uncertainty is right, and the same seed flies the same.
func TestMission(t *testing.T) {
	b := fly(t, square(nil), obj{"simulation": obj{"duration": "26 s"}})
	one, two, other := b.simulate(), b.simulate(), b.simulate(obj{"seed": 2.0})
	if !bytes.Equal(b.file(one, "telemetry.csv"), b.file(two, "telemetry.csv")) {
		t.Error("two flights with the same seed differ")
	}
	if bytes.Equal(b.file(one, "telemetry.csv"), b.file(other, "telemetry.csv")) {
		t.Error("another seed flies the same")
	}
	off := b.simulate(obj{"overrides": arr{change("sensors.imu.pos", arr{0.08, -0.05, 0.02}), change("sensors.uwb.pos", arr{-0.1, 0.0, 0.05})}})
	for what, r := range map[string]struct {
		v float64
		m string
	}{"landed": {1, "landed"}, "never saturated": {0, "saturated"}, "in control": {0, "control_lost"}} {
		b.near(what, b.metric(one, r.m), r.v, 0)
		b.near(what+", other seed", b.metric(other, r.m), r.v, 0)
		b.near(what+", imu off the middle", b.metric(off, r.m), r.v, 0)
	}
	b.near("largest distance from the plan", b.metric(one, "position_error_max"), 0, 0.15)
	b.near("landing point", b.metric(one, "landing_error"), 0, 0.08)
	// The readings scatter by 5, 5 and 10 cm; the filter must do much better.
	b.near("position estimate", b.metric(one, "position_estimate_rms"), 0, 0.03)
	b.near("position estimate, imu off the middle", b.metric(off, "position_estimate_rms"), 0, 0.03)
	// 450 fixes on three axes: the mean square scatters by sqrt(2/1350) = 0.04.
	b.near("innovations", b.metric(one, "innovation_ratio"), 1, 0.15)
	b.near("innovations, imu off the middle", b.metric(off, "innovation_ratio"), 1, 0.15)
	if d, e := b.metric(one, "heading_estimate_max"), b.metric(one, "heading_drift_expected"); d > 4*e {
		t.Errorf("the heading drifts by %g, its noise explains %g", d, e)
	}
}

// Rotors with little thrust to spare and a hard turn: the mixer gives up yaw and
// height, not the attitude.
func TestMixerAtItsLimit(t *testing.T) {
	over := arr{}
	for _, r := range []string{"r0", "r1", "r2", "r3"} {
		over = append(over, change("actuators."+r+".max_speed", "660 rad/s")) // 1.48 times the weight
	}
	b := fly(t, obj{"state": "truth", "attitude_steps": arr{obj{"at": "6 s", "roll": "35 deg", "yaw": "60 deg"}}}, obj{"simulation": obj{"duration": "9 s"}})
	r := b.simulate(obj{"overrides": over})
	if s := b.metric(r, "saturated"); s <= 0 || s > 0.3 {
		t.Errorf("saturated for %g of the flight", s)
	}
	b.near("control lost", b.metric(r, "control_lost"), 0, 0)
	b.near("roll at the end", b.metric(r, "final_quad_roll"), 35*math.Pi/180, 1e-3)
	b.near("yaw at the end", b.metric(r, "final_quad_yaw"), 60*math.Pi/180, 5e-3)
	for _, name := range []string{"r0", "r1", "r2", "r3"} {
		if p := b.metric(r, "peak_"+name+"_rotor_speed"); p > 660*(1+1e-12) {
			t.Errorf("%s reached %g rad/s", name, p)
		}
	}
}

// A ball falling through air: v = vt tanh(g t/vt) with vt = sqrt(2 m g/(rho C A)).
// In a wind it ends at the wind's speed sideways.
func TestAir(t *testing.T) {
	ball := urdf(link("ball", "0 0 0", "0.1", "1e-4", ""))
	air := obj{"density": "1.225 kg/m^3", "drag": arr{obj{"body": "ball", "coefficient": 0.5, "area": "100 cm^2"}}}
	b := open(t).experiment("ball.urdf", ball, obj{"world": obj{"air": air}, "simulation": obj{"duration": "2 s"}})
	r := b.simulate()
	vt := math.Sqrt(2 * 0.1 * g / (1.225 * 0.5 * 0.01))
	v := vt * math.Tanh(g*2/vt)
	// First order in the step: the relative error is about g dt/vt = 5e-4 at most.
	b.near("falling speed", b.metric(r, "final_ball_speed"), v, 3e-4*v)
	b.near("height", b.metric(r, "final_ball_z"), -vt*vt/g*math.Log(math.Cosh(g*2/vt)), 1e-3*vt)
	b.near("drag", b.metric(r, "peak_ball_air_drag"), 1.225*0.5*0.01/2*v*v, 1e-3)

	// Without gravity, a wind of 5 m/s from 1 s to 3 s: v = w - w/(1 + k w t/m).
	air["wind"], air["from"], air["until"] = arr{"5 m/s", 0.0, 0.0}, "1 s", "3 s"
	b = open(t).experiment("ball.urdf", ball, obj{"world": obj{"gravity": arr{0.0, 0.0, 0.0}, "air": air}, "simulation": obj{"duration": "3 s"}})
	r = b.simulate()
	k := 1.225 * 0.5 * 0.01 / 2 / 0.1
	b.near("speed in the wind", b.metric(r, "final_ball_speed"), 5-5/(1+k*5*2), 1e-3)
	if x := b.column(r, "ball x [m]"); x[99] != 0 || x[len(x)-1] <= 0 {
		t.Errorf("x is %g before the wind and %g after it", x[99], x[len(x)-1])
	}
	b.near("drift after 2 s of wind", b.metric(r, "final_ball_x"), 5*2-math.Log(1+k*5*2)/k, 2e-3)
}

// In a steady wind the vehicle leans by atan(D/(m g)) and its thrust carries both.
func TestHoverInWind(t *testing.T) {
	b := fly(t, obj{"state": "truth", "settle": "3 s"}, obj{"world": obj{"air": obj{"density": "1.225 kg/m^3", "wind": arr{"3 m/s", "-4 m/s", 0.0},
		"drag": arr{obj{"body": "quad", "coefficient": 1.0, "area": "0.03 m^2"}}}}, "simulation": obj{"duration": "25 s"}})
	r := b.simulate()
	d, w := 1.225*0.03*25/2, flyMass*g
	b.near("lean", b.metric(r, "hover_tilt"), math.Atan(d/w), 1e-5)
	s := math.Sqrt(math.Hypot(w, d) / (4 * flyKT))
	b.near("rotor speed", b.metric(r, "hover_rotor_speed"), s, 1e-5*s)
	b.near("place", b.metric(r, "hover_offset"), 0, 1e-3)
}

func TestQuadrotorRefusals(t *testing.T) {
	for want, control := range map[string]obj{
		"unknown field 'speed'":               {"speed": 3.0},
		"give up the position":                square(obj{"attitude_steps": arr{obj{"at": "3 s", "roll": "1 deg"}}}),
		"before the end of the calibration":   {"attitude_steps": arr{obj{"at": "0.5 s", "roll": "1 deg"}}},
		"position_bandwidth must be a number": {"position_bandwidth": "fast"},
		`state must be "sensors" or "truth"`:  {"state": "perfect"},
	} {
		fly(t, control, nil).Fail("robot.simulate", params(), want)
	}
	fly(t, nil, obj{"sensors": arr{}}).Fail("robot.simulate", params(), "needs an imu and a gps sensor")
	e := flight(nil)
	e["actuators"] = e["actuators"].(arr)[:3]
	open(t).experiment("quad.urdf", flyer(), e).Fail("robot.simulate", params(), "needs at least four rotors on one body")
	weak := arr{}
	for _, r := range []string{"r0", "r1", "r2", "r3"} {
		weak = append(weak, change("actuators."+r+".max_speed", "550 rad/s"))
	}
	fly(t, nil, nil).Fail("robot.simulate", params(obj{"overrides": weak}), "needs at least 1.2 times the weight")
}
