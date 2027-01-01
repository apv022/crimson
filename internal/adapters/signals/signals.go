// Package signals adapts SciPy for linear systems, control loops, filters and
// spectra.
package signals

import (
	"context"
	_ "embed"

	"github.com/apv022/crimson/internal/adapters/pylib"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

const domain = "signals"

var (
	//go:embed lti.py
	ltiPy string
	//go:embed system.py
	systemPy string
	//go:embed pid.py
	pidPy string
	//go:embed sampled.py
	sampledPy string
	//go:embed filter.py
	filterPy string
	//go:embed spectrum.py
	spectrumPy string
)

func run(name, source string, files ...string) func(context.Context, *op.Env) (*op.Result, error) {
	return func(ctx context.Context, env *op.Env) (*op.Result, error) {
		c, err := pylib.Constants(env, "constants")
		if err != nil {
			return nil, err
		}
		return pylib.Job{Name: name, Source: source, Needs: []string{"numpy", "scipy"}, Files: files, Extra: map[string]any{"constants": c},
			Lib: map[string]string{"lti.py": ltiPy, "system.py": systemPy, "sampled.py": sampledPy}}.Run(ctx, env)
	}
}

func constants(example string) schema.Field {
	s := schema.Obj().OpenObj().Doc("Names and values used in the expressions, such as " + example + ". Quantities are converted to SI. Sweep one with constants.<name>.")
	s.Title = "Constants"
	return schema.F("constants", s)
}

func matrix(title, doc string) *schema.Schema {
	return (&schema.Schema{Type: schema.String, Title: title, Format: schema.Multiline}).Doc(doc)
}

func signalFields() []schema.Field {
	return []schema.Field{
		schema.F("file", schema.FilePath("Signal file", ".csv", ".json", ".txt").Doc("A table with a header row such as t [s], voltage [V]. Without a file the formula below is used.")),
		schema.F("column", schema.Str("Signal column").Doc("Name or number; empty takes the first one after time.")),
		schema.F("time_column", schema.Str("Time column").Doc("Name or number; empty looks for t or time.")),
		schema.F("rate", schema.Qty("Sampling rate", "Hz").Pos().Doc("For a formula, or for a file without a time column (a time column wins).").With("1 kHz")),
		schema.F("signal", schema.Str("Signal formula").Doc("A function of t in seconds.").With("sin(2*pi*50*t) + 0.2*sin(2*pi*150*t)")),
		schema.F("duration", schema.Qty("Duration of the formula", "s").Pos().With(1.0)),
	}
}

func init() {
	need := []string{"python:numpy,scipy"}
	op.Register(op.Func{S: op.Spec{
		ID: "signals.system", Domain: domain, Title: "Linear system analysis", Needs: need,
		Summary: "Bode diagram, step and impulse response, poles and zeros, and stability margins of a transfer function or state-space model.",
		Params: schema.Obj(
			schema.F("system", schema.Str("Transfer function").Doc("A ratio of polynomials in s (or z with a sample time), such as 10*(s + 1)/(s*(s^2 + 2*s + 10)).").With("1/(s^2 + 0.4*s + 1)")),
			schema.F("a", matrix("State matrix A", "Fill in A, B and C to use a state-space model instead. Rows separated by ; or new lines.")), schema.F("b", matrix("Input matrix B", "")),
			schema.F("c", matrix("Output matrix C", "")), schema.F("d", matrix("Feedthrough D", "Empty means zero.")),
			schema.F("input", schema.Int("Input number").With(1.0).AtLeast(1).Adv()), schema.F("output", schema.Int("Output number").With(1.0).AtLeast(1).Adv()),
			schema.F("delay", schema.Qty("Dead time", "s").With(0.0).AtLeast(0)),
			schema.F("sample_time", schema.Qty("Sample time", "s").With(0.0).AtLeast(0).Doc("0 for a continuous system.")),
			schema.F("closed_loop", schema.Bool("Show responses with unity feedback").With(false).Doc("The step and impulse responses are then of L/(1+L).")),
			schema.F("duration", schema.Qty("Response time", "s").Pos().Doc("Empty picks one from the poles.")),
			schema.F("from", schema.Qty("Lowest frequency", "Hz").Pos().Adv()), schema.F("to", schema.Qty("Highest frequency", "Hz").Pos().Adv()), constants(`{"K": 10}`)),
		Metrics: []op.MetricDoc{{Name: "stable", Description: "1 or 0"}, {Name: "dc_gain", Description: "gain at zero frequency"}, {Name: "gain_margin_db", Description: "gain margin in dB under unity negative feedback"},
			{Name: "phase_margin", Unit: "deg", Description: "phase margin under unity negative feedback"}, {Name: "gain_crossover", Unit: "Hz", Description: "where the gain is 1"}, {Name: "phase_crossover", Unit: "Hz", Description: "where the phase is -180 deg"},
			{Name: "delay_margin", Unit: "s", Description: "extra dead time the loop tolerates"}, {Name: "closed_loop_stable", Description: "1 or 0"}, {Name: "bandwidth", Unit: "Hz", Description: "-3 dB bandwidth"},
			{Name: "rise_time", Unit: "s", Description: "10 % to 90 %"}, {Name: "settling_time", Unit: "s", Description: "to 2 %"}, {Name: "overshoot", Unit: "%", Description: "of the step response"}, {Name: "min_damping", Description: "smallest damping ratio"}},
		Assumptions: []string{"Linear, time-invariant, one input and one output at a time."},
	}, F: run("lti_system", systemPy)})

	op.Register(op.Func{S: op.Spec{
		ID: "signals.pid", Domain: domain, Title: "PID control loop", Needs: need,
		Summary: "Simulate a plant under PID control with dead time, actuator limits, sampling and a load disturbance, and report the margins.",
		Params: schema.Obj(
			schema.F("plant", schema.Str("Plant").Doc("Transfer function in s, such as K/((T*s + 1)*(0.1*s + 1)).").With("1/((s + 1)*(0.2*s + 1))")),
			schema.F("delay", schema.Qty("Dead time", "s").With(0.0).AtLeast(0)),
			schema.F("kp", schema.Num("Proportional gain Kp").With(4.0)), schema.F("ki", schema.Num("Integral gain Ki").With(3.0).Doc("In 1/s times the unit of Kp.")), schema.F("kd", schema.Num("Derivative gain Kd").With(0.0).Doc("In s times the unit of Kp.")),
			schema.F("derivative_filter", schema.Qty("Derivative filter time", "s").With("10 ms").AtLeast(0)), schema.F("derivative_on", schema.Pick("Derivative acts on", "error", "measurement").Adv()),
			schema.F("setpoint", schema.Num("Setpoint step").With(1.0)), schema.F("disturbance", schema.Num("Disturbance step").With(0.0).Doc("Added to the controller output at the plant input.")),
			schema.F("disturbance_time", schema.Qty("Disturbance at", "s").AtLeast(0).Doc("Empty means halfway.")),
			schema.F("minimum", schema.Num("Actuator minimum").Doc("Empty means no limit.")), schema.F("maximum", schema.Num("Actuator maximum")),
			schema.F("anti_windup", schema.Bool("Stop integrating at a limit").With(true).Adv()),
			schema.F("sample_time", schema.Qty("Controller sample time", "s").With(0.0).AtLeast(0).Doc("0 for a continuous controller.")),
			schema.F("duration", schema.Qty("Simulated time", "s").Pos().Doc("Empty picks one from the closed-loop poles.")), constants(`{"K": 2, "T": "500 ms"}`)),
		Metrics: []op.MetricDoc{{Name: "overshoot", Unit: "%", Description: "over the setpoint"}, {Name: "rise_time", Unit: "s", Description: "10 % to 90 %"}, {Name: "settling_time", Unit: "s", Description: "to 2 %"},
			{Name: "steady_error", Description: "setpoint minus output before any disturbance"}, {Name: "iae", Unit: "s", Description: "integral of the absolute error"}, {Name: "phase_margin", Unit: "deg", Description: "of the open loop"},
			{Name: "gain_margin_db", Description: "of the open loop, in dB"}, {Name: "closed_loop_stable", Description: "1 or 0"}, {Name: "actuator_max", Description: "largest controller output"}, {Name: "disturbance_deviation", Description: "largest deviation after the disturbance"}},
		Assumptions: []string{"Linear plant at rest at zero; controller u = Kp e + Ki integral(e) + Kd de/dt with a first-order derivative filter."},
	}, F: run("pid", pidPy)})

	op.Register(op.Func{S: op.Spec{
		ID: "signals.filter", Domain: domain, Title: "Filter a signal", Needs: need,
		Summary: "Design a digital filter and apply it to a recorded signal or a formula.",
		Params: schema.Obj(append(signalFields(),
			schema.F("family", schema.Pick("Filter", "butterworth", "chebyshev1", "chebyshev2", "elliptic", "bessel", "fir").Doc("fir is a windowed-sinc filter with a Hamming window.")),
			schema.F("band", schema.Pick("Band", "lowpass", "highpass", "bandpass", "bandstop")),
			schema.F("cutoff", schema.Qty("Cutoff", "Hz").Pos().With("100 Hz").Doc("-3 dB point for Butterworth and Bessel, ripple edge for Chebyshev 1 and elliptic, stopband edge for Chebyshev 2, -6 dB for FIR.")),
			schema.F("cutoff2", schema.Qty("Second cutoff", "Hz").Pos().Doc("For band filters.")),
			schema.F("order", schema.Int("Order").With(4.0).Range(1, 4000).Doc("Band filters have twice this order. FIR filters use order + 1 taps.")),
			schema.F("ripple", schema.Num("Passband ripple in dB").With(1.0).Pos().Adv()), schema.F("attenuation", schema.Num("Stopband attenuation in dB").With(40.0).Pos().Adv()),
			schema.F("zero_phase", schema.Bool("Forwards and backwards (no phase shift)").With(false)),
			schema.F("check_frequency", schema.Qty("Also report the gain at", "Hz").Pos()), constants(`{"f0": "50 Hz"}`))...),
		Metrics: []op.MetricDoc{{Name: "gain_at_cutoff_db", Description: "gain at the cutoff in dB"}, {Name: "gain_at_check_db", Description: "gain at the check frequency in dB"}, {Name: "rms_before", Description: "RMS of the input"}, {Name: "rms_after", Description: "RMS of the output"},
			{Name: "sampling_rate", Unit: "Hz", Description: "sampling rate"}, {Name: "max_pole_radius", Description: "below 1 means stable"}, {Name: "settling_samples", Description: "length of the start-up effect"}},
	}, F: run("filtering", filterPy, "file")})

	op.Register(op.Func{S: op.Spec{
		ID: "signals.spectrum", Domain: domain, Title: "Spectrum", Needs: need,
		Summary: "Amplitude spectrum, largest frequencies, harmonic distortion and power spectral density of a signal.",
		Params: schema.Obj(append(signalFields(),
			schema.F("window", schema.Pick("Window", "hann", "rectangular", "hamming", "blackman-harris", "flat-top").Doc("Flat-top reads amplitudes best, rectangular is exact for whole periods.")),
			schema.F("remove", schema.Pick("Remove first", "mean", "line", "nothing")), schema.F("highest", schema.Qty("Show up to", "Hz").Pos()),
			schema.F("log", schema.Bool("Logarithmic amplitude").With(false)), schema.F("segment", schema.Int("Welch segment length").With(0.0).AtLeast(0).Doc("0 picks an eighth of the record.").Adv()), constants(`{"f0": "50 Hz"}`))...),
		Metrics: []op.MetricDoc{{Name: "peak_frequency", Unit: "Hz", Description: "largest line"}, {Name: "peak_amplitude", Description: "its amplitude"}, {Name: "second_frequency", Unit: "Hz", Description: "second largest line"}, {Name: "rms", Description: "root mean square"},
			{Name: "thd", Unit: "%", Description: "total harmonic distortion"}, {Name: "resolution", Unit: "Hz", Description: "line spacing"}},
	}, F: run("spectrum", spectrumPy, "file")})
}
