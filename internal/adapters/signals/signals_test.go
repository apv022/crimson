package signals

import (
	"fmt"
	"math"
	"strings"
	"testing"

	_ "github.com/apv022/crimson/internal/adapters/numerics" // script.octave
	. "github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
)

const hz = 2 * math.Pi

func TestSecondOrder(t *testing.T) {
	b := New(t)
	r := b.Run("signals.system", P{"system": "wn^2/(s^2 + 2*z*wn*s + wn^2)", "constants": P{"wn": 10.0, "z": 0.2}})
	z, wn := 0.2, 10.0
	wd := wn * math.Sqrt(1-z*z)
	b.Near(r, "overshoot", 100*math.Exp(-math.Pi*z/math.Sqrt(1-z*z)), 1e-3, "%")
	b.Near(r, "peak_time", math.Pi/wd, 1e-5, "s")
	b.Near(r, "resonance_frequency", wn*math.Sqrt(1-2*z*z)/hz, 1e-6, "Hz")
	b.Near(r, "resonance_peak_db", -20*math.Log10(2*z*math.Sqrt(1-z*z)), 1e-9, "")
	b.Near(r, "min_damping", z, 1e-12, "")
	b.Near(r, "bandwidth", wn*math.Sqrt(1-2*z*z+math.Sqrt(2-4*z*z+4*z*z*z*z))/hz, 1e-9, "Hz")
	b.Near(r, "stable", 1, 0, "")
	v := b.View(r, "plot", "Bode")
	if !v.Plot.X.Log || v.Plot.Y2 == nil || len(v.Plot.Series) != 2 {
		t.Errorf("bode %+v", v.Plot.X)
	}
	if last := v.Plot.Series[1].Y; math.Abs(last[len(last)-1]+180) > 1 {
		t.Errorf("phase ends at %g", last[len(last)-1])
	}
}

// Time constants thirteen decades apart: nothing may be rounded away.
func TestSpreadTimeConstants(t *testing.T) {
	b := New(t)
	r := b.Run("signals.system", P{"system": "1/((1e-10*s + 1)*(1000*s + 1))"})
	b.Near(r, "stable", 1, 0, "")
	b.Near(r, "bandwidth", 1/(2000*math.Pi), 1e-12, "Hz")
	b.Near(r, "rise_time", 1000*math.Log(9), 1e-2, "s")
	// A resonance of quality 5000 between the grid points of a plain sweep.
	r = b.Run("signals.system", P{"system": "1/(s^2 + 0.0002*s + 1)"})
	b.Near(r, "resonance_peak_db", 20*math.Log10(5000), 1e-5, "")
	b.Near(r, "gain_crossover", math.Sqrt(2-0.0002*0.0002)/hz, 1e-9, "Hz")
}

func TestMargins(t *testing.T) {
	b := New(t)
	// K/(s(s+1)(s+2)): phase crossover at sqrt(2) rad/s, gain margin 6/K.
	r := b.Run("signals.system", P{"system": "2/(s*(s+1)*(s+2))"})
	b.Near(r, "gain_margin_db", 20*math.Log10(3), 1e-9, "")
	b.Near(r, "phase_crossover", math.Sqrt2/hz, 1e-9, "Hz")
	b.Near(r, "closed_loop_stable", 1, 0, "")
	r = b.Run("signals.system", P{"system": "7/(s*(s+1)*(s+2))"})
	b.Near(r, "closed_loop_stable", 0, 0, "")
	// Integrator with dead time T: gain margin pi/(2 K T), phase margin 90 - K T in degrees.
	r = b.Run("signals.system", P{"system": "2/s", "delay": "0.3 s"})
	b.Near(r, "gain_margin_db", 20*math.Log10(math.Pi/(2*0.6)), 1e-8, "")
	b.Near(r, "phase_margin", 90-0.6*180/math.Pi, 1e-8, "deg")
	// Discrete integrator Ts/(z-1) with gain 1: gain margin 2/Ts at half the sampling rate.
	r = b.Run("signals.system", P{"system": "0.5/(z-1)", "sample_time": 0.5})
	b.Near(r, "gain_margin_db", 20*math.Log10(4), 1e-6, "")
	b.Fail("signals.system", P{"system": "s^2/(s+1)"}, "higher degree")
	b.Fail("signals.system", P{"system": "exp(-s)/(s+1)"}, "dead time")
	b.Fail("signals.system", P{"system": `__import__("os")`}, "not an available function")
}

// The same systems through Octave's control package, an independent
// implementation (SLICOT).
func TestAgainstOctaveControl(t *testing.T) {
	b := New(t)
	if Missing("octave") {
		t.Skip("Octave is not installed")
	}
	r := b.Run("signals.system", P{"system": "50*(s+2)/(s*(s+1)*(s^2+4*s+100))"})
	ss := b.Run("signals.system", P{"a": "0 1 0; -20 -2 1; 0 0 -5", "b": "0 0; 0 1; 1 0", "c": "1 0 0; 0 1 0", "input": 1, "output": 1})
	o := b.Wait(b.Submit("script.octave", P{"code": `pkg load control
[gm, pm, wg, wp] = margin (tf (50*[1 2], conv ([1 1 0], [1 4 100])));
crimson_metric ("gm", 20*log10 (gm)); crimson_metric ("pm", pm); crimson_metric ("wg", wg); crimson_metric ("wp", wp);
G = ss ([0 1 0; -20 -2 1; 0 0 -5], [0 0; 0 1; 1 0], [1 0 0; 0 1 0], zeros (2));
crimson_metric ("dc", dcgain (G)(1,1));
[y, t] = step (G(1,1), 8, 0.001);
crimson_metric ("peak", max (y));
`}).ID)
	if o.Status != jobs.Succeeded {
		if strings.Contains(o.Error.Message, "control") {
			t.Skip("the Octave control package is not installed")
		}
		t.Fatalf("%+v", o.Error)
	}
	get := func(n string) float64 { return float64(o.Metrics[n].Value) }
	b.Near(r, "gain_margin_db", get("gm"), 1e-6, "")
	b.Near(r, "phase_margin", get("pm"), 1e-6, "deg")
	b.Near(r, "phase_crossover", get("wg")/hz, 1e-7, "Hz")
	b.Near(r, "gain_crossover", get("wp")/hz, 1e-7, "Hz")
	b.Near(ss, "dc_gain", get("dc"), 1e-12, "")
	b.Near(ss, "peak", get("peak"), 1e-7, "")
	b.Near(ss, "controllable_rank", 3, 0, "")
	t.Logf("Octave %s: gm %.6f dB, pm %.6f deg", o.Solvers[0].Version, get("gm"), get("pm"))
}

func TestPID(t *testing.T) {
	b := New(t)
	// Integral control of 1/(s+1): closed loop 1/(s^2+s+1), damping 0.5.
	z := 0.5
	over := 100 * math.Exp(-math.Pi*z/math.Sqrt(1-z*z))
	r := b.Run("signals.pid", P{"plant": "1/(s+1)", "kp": 0.0, "ki": 1.0, "duration": 30.0})
	b.Near(r, "overshoot", over, 1e-4, "%")
	b.Near(r, "peak_time", math.Pi/math.Sqrt(0.75), 1e-4, "s")
	b.Near(r, "steady_error", 0, 1e-5, "")
	b.Near(r, "closed_loop_stable", 1, 0, "")
	// The time-marching path (limits never reached) must agree with it.
	m := b.Run("signals.pid", P{"plant": "1/(s+1)", "kp": 0.0, "ki": 1.0, "duration": 30.0, "maximum": 100.0})
	b.Near(m, "overshoot", over, 0.1, "%")
	// Full PID through both paths.
	p := P{"plant": "2/((s+1)*(0.5*s+1)*(0.1*s+1))", "kp": 2.0, "ki": 1.5, "kd": 0.6, "derivative_filter": 0.02, "duration": 12.0, "disturbance": 0.5, "disturbance_time": 6.0}
	r = b.Run("signals.pid", p)
	p["maximum"] = 1e6
	m = b.Run("signals.pid", p)
	for _, k := range []string{"overshoot", "settling_time", "iae", "disturbance_deviation"} {
		b.Near(m, k, float64(r.Metrics[k].Value), 0.01*math.Abs(float64(r.Metrics[k].Value)), r.Metrics[k].Unit)
	}
	// Proportional control of an integrator with 1 s dead time, by the method
	// of steps: y = 1.5 at t = 3 s is the peak.
	r = b.Run("signals.pid", P{"plant": "1/s", "kp": 1.0, "ki": 0.0, "delay": 1.0, "duration": 40.0})
	b.Near(r, "overshoot", 50, 0.2, "%")
	b.Near(r, "peak_time", 3, 0.01, "s")
	b.Near(r, "closed_loop_stable", 1, 0, "") // K T = 1 < pi/2
	r = b.Run("signals.pid", P{"plant": "1/s", "kp": 1.7, "ki": 0.0, "delay": 1.0, "duration": 40.0})
	b.Near(r, "closed_loop_stable", 0, 0, "") // K T = 1.7 > pi/2
	// Actuator limit: 1/s driven at the limit 0.5 reaches 1 after 2 s.
	r = b.Run("signals.pid", P{"plant": "1/s", "kp": 100.0, "ki": 0.0, "minimum": -0.5, "maximum": 0.5, "duration": 4.0})
	b.Near(r, "rise_time", 1.6, 1e-3, "s")
	b.Near(r, "actuator_max", 0.5, 0, "")
	// Windup: anti-windup must reduce the overshoot.
	w := P{"plant": "1/(s+1)^2", "kp": 5.0, "ki": 4.0, "minimum": 0.0, "maximum": 1.5, "duration": 25.0}
	with := b.Run("signals.pid", w)
	w["anti_windup"] = false
	without := b.Run("signals.pid", w)
	if a, c := with.Metrics["overshoot"].Value, without.Metrics["overshoot"].Value; !(a < c) {
		t.Errorf("overshoot with anti-windup %v, without %v", a, c)
	}
	// Sampled at 0.1 s: y[k+1] = y[k] + 0.1*5*(1-y[k]) halves the error each sample.
	r = b.Run("signals.pid", P{"plant": "1/s", "kp": 5.0, "ki": 0.0, "sample_time": 0.1, "duration": 1.0})
	b.Near(r, "steady_error", math.Pow(0.5, 10), 1e-9, "")
	b.Fail("signals.pid", P{"plant": "s/(s+1)"}, "more poles than zeros")
}

func csv(fs float64, n int, f func(t float64) float64) string {
	var s strings.Builder
	s.WriteString("t [ms],voltage [V]\n")
	for i := range n {
		t := float64(i) / fs
		fmt.Fprintf(&s, "%.9g,%.12g\n", 1000*t, f(t))
	}
	return s.String()
}

func TestFilter(t *testing.T) {
	b := New(t).File("data/v.csv", csv(2000, 4000, func(t float64) float64 { return 2*math.Sin(hz*20*t) + math.Sin(hz*400*t) }))
	r := b.Run("signals.filter", P{"file": "data/v.csv", "cutoff": 80.0, "order": 4, "check_frequency": 400.0, "zero_phase": true})
	b.Near(r, "sampling_rate", 2000, 1e-6, "Hz")
	b.Near(r, "gain_at_cutoff_db", 2*-10*math.Log10(2), 1e-9, "")
	// Butterworth through the bilinear transform with prewarping.
	ratio := math.Tan(math.Pi*400/2000) / math.Tan(math.Pi*80/2000)
	b.Near(r, "gain_at_check_db", 2*-10*math.Log10(1+math.Pow(ratio, 8)), 1e-6, "")
	b.Near(r, "rms_before", math.Sqrt(2.5), 1e-9, "V")
	b.Near(r, "rms_after", math.Sqrt(2), 2e-3, "V")
	for _, f := range []string{"chebyshev1", "chebyshev2", "elliptic", "bessel", "fir"} {
		r = b.Run("signals.filter", P{"file": "data/v.csv", "family": f, "cutoff": 100.0, "order": map[bool]int{true: 200, false: 5}[f == "fir"], "check_frequency": 400.0})
		if g := float64(r.Metrics["gain_at_check_db"].Value); g > -38 {
			t.Errorf("%s: %g dB at 400 Hz", f, g)
		}
	}
	r = b.Run("signals.filter", P{"file": "data/v.csv", "family": "chebyshev1", "cutoff": 100.0, "ripple": 1.0})
	b.Near(r, "gain_at_cutoff_db", -1, 1e-9, "")
	b.Fail("signals.filter", P{"file": "data/v.csv", "cutoff": 1200.0}, "half the sampling rate")
}

func TestSpectrum(t *testing.T) {
	b := New(t)
	r := b.Run("signals.spectrum", P{"signal": "1 + 3*sin(2*pi*50*t) + 0.3*cos(2*pi*150*t)", "window": "rectangular"})
	b.Near(r, "peak_frequency", 50, 1e-9, "Hz")
	b.Near(r, "peak_amplitude", 3, 1e-9, "")
	b.Near(r, "second_amplitude", 0.3, 1e-9, "")
	b.Near(r, "thd", 10, 1e-6, "%")
	b.Near(r, "rms", math.Sqrt(1+4.5+0.045), 1e-9, "")
	// Between two lines: 50.3 Hz with 1 Hz spacing.
	r = b.Run("signals.spectrum", P{"signal": "3*sin(2*pi*50.3*t)", "window": "blackman-harris"})
	b.Near(r, "peak_frequency", 50.3, 0.01, "Hz")
	b.Near(r, "peak_amplitude", 3, 0.03, "")
	b.Near(r, "rms_from_density", 3/math.Sqrt2, 0.05, "")
	b.File("data/v.csv", csv(500, 1000, func(t float64) float64 { return 0.25 * math.Sin(hz*60*t) }))
	r = b.Run("signals.spectrum", P{"file": "data/v.csv", "column": "voltage"})
	b.Near(r, "peak_frequency", 60, 0.01, "Hz")
	b.Near(r, "peak_amplitude", 0.25, 1e-3, "V")
	b.Fail("signals.spectrum", P{"signal": "sin(x)"}, "unknown name 'x'")
}

// Crossovers far from every pole and zero used to be missing without a word.
func TestDistantCrossovers(t *testing.T) {
	b := New(t)
	// |L| = 1 at w = 1e4 rad/s: sqrt(w^2 + 1) = 1e4.
	r := b.Run("signals.system", P{"system": "1e4/(s+1)"})
	b.Near(r, "gain_crossover", math.Sqrt(1e8-1)/hz, 1e-6, "Hz")
	b.Near(r, "phase_margin", 180-math.Atan(math.Sqrt(1e8-1))*180/math.Pi, 1e-9, "deg")
	r = b.Run("signals.system", P{"system": "0.001/(s*(s+10))"})
	b.Near(r, "gain_crossover", 1e-4/hz, 1e-13, "Hz")
	// Three crossovers; the one that runs out of phase first is not the one
	// with the smallest phase margin. Values from a dense scan of |L(jw)|.
	r = b.Run("signals.system", P{"system": "1/(s*(2*s+1)) + 3*s/(s^2+0.2*s+2500)"})
	b.Near(r, "phase_margin", 38.64288247, 1e-6, "deg")
	b.Near(r, "delay_margin", 0.03178097, 1e-8, "s")
}

// A line between two bins is read through the window's own shape.
func TestSpectrumBetweenLines(t *testing.T) {
	b := New(t)
	for _, w := range []string{"hann", "hamming", "blackman-harris", "flat-top"} {
		r := b.Run("signals.spectrum", P{"signal": "2*sin(2*pi*50.37*t) + 0.3*cos(2*pi*180.81*t + 1)", "window": w})
		b.Near(r, "peak_frequency", 50.37, 1e-3, "Hz")
		b.Near(r, "peak_amplitude", 2, 2e-3, "")
		b.Near(r, "second_frequency", 180.81, 2e-3, "Hz")
		b.Near(r, "second_amplitude", 0.3, 1e-3, "")
	}
}
