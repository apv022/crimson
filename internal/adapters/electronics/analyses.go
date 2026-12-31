package electronics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

var baseAssumptions = []string{
	"Ideal lumped components: no parasitics, tolerances, heating or ratings beyond what the models state.",
	"Built-in part models are typical values, not datasheet limits.",
}

func assume(more ...string) []string { return append(more, baseAssumptions...) }

var opOperatingPoint = op.Func{S: op.Spec{
	ID: "circuit.op", Domain: domain, Title: "Operating point", Needs: []string{"ngspice"},
	Summary: "DC voltages, currents and power of a circuit. Capacitors are open and inductors are shorts.",
	Params:  circuitFields(),
	Metrics: []op.MetricDoc{
		{Name: "v_<node>", Unit: "V", Description: "Voltage of each node."},
		{Name: "i_<ref>", Unit: "A", Description: "Current through each part, from its first to its second terminal (collector or drain current for transistors)."},
		{Name: "output", Description: "The output signal."},
		{Name: "power_supplied", Unit: "W", Description: "Net power delivered by all sources and op-amp outputs."},
	},
	Assumptions: assume("Steady state: a step source is at its final value, a pulse at its low level and a sine at its offset unless value says otherwise."),
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := load(env)
	if err != nil {
		return nil, err
	}
	out, err := c.output(env.Str("output"))
	if err != nil {
		return nil, err
	}
	if err := c.checkDC(); err != nil {
		return nil, err
	}
	var all []signal
	var saves []string
	for i := range c.Components {
		p := &c.Components[i]
		all = append(all, signal{Name: "I(" + p.Ref + ")", part: p})
		r := strings.ToLower(p.Ref)
		switch p.Kind {
		case "Q":
			saves = append(saves, "@"+r+"[ib]", "@"+r+"[gm]")
		case "M":
			saves = append(saves, "@"+r+"[gm]", "@"+r+"[vth]")
		}
	}
	s, err := simulate(ctx, env, c, ".op", false, 0, 1, append(savesFor(all), saves...))
	if err != nil {
		return nil, err
	}
	r := s.res
	first := func(sig signal) (float64, error) {
		v, err := s.eval(sig)
		if err != nil {
			return 0, err
		}
		return real(v[0]), nil
	}
	rows := [][]any{}
	for _, n := range c.Nodes() {
		v, err := first(signal{a: n, b: "0"})
		if err != nil {
			return nil, err
		}
		r.Set("v_"+n, op.M(v, "V", "Voltage of node "+n))
		rows = append(rows, []any{n, v})
	}
	r.Add(op.TableView("Node voltages", []op.Column{{Name: "Node"}, {Name: "Voltage", Unit: "V"}}, rows))
	rows = [][]any{}
	var devices [][]any
	supplied := 0.0
	dev := func(name string) float64 {
		for _, n := range []string{name, "v(" + name + ")", "i(" + name + ")"} {
			if v, err := s.p.get(n); err == nil {
				return real(v[0])
			}
		}
		return math.NaN()
	}
	for _, sig := range all {
		p := sig.part
		i, err := first(sig)
		if err != nil {
			return nil, err
		}
		volt := func(a, b int) float64 {
			v, _ := first(signal{a: p.N[a], b: p.N[b]})
			return v
		}
		var across, power float64
		ref := strings.ToLower(p.Ref)
		switch p.Kind {
		case "OPAMP":
			across, _ = first(signal{a: p.N[2], b: "0"})
			power = across * i
			supplied -= power
		case "Q":
			across = volt(0, 2)
			ib := dev("@" + ref + "[ib]")
			power = across*i + volt(1, 2)*ib
			devices = append(devices, []any{p.Ref, p.Model, volt(1, 2), across, ib, i, dev("@" + ref + "[gm]"), bjtRegion(c, p, volt(1, 2), volt(1, 0))})
		case "M":
			across = volt(0, 2)
			power = across * i
			vth := dev("@" + ref + "[vth]")
			devices = append(devices, []any{p.Ref, p.Model, volt(1, 2), across, 0.0, i, dev("@" + ref + "[gm]"), mosRegion(volt(1, 2), across, vth, c.modelType(p.Model))})
		default:
			across = volt(0, 1)
			power = across * i
			if p.Kind == "V" || p.Kind == "I" {
				supplied -= power
			}
		}
		r.Set("i_"+ref, op.M(i, "A", "Current through "+p.Ref))
		rows = append(rows, []any{p.Ref, across, i, power})
	}
	r.Add(op.TableView("Parts", []op.Column{{Name: "Part"}, {Name: "Voltage", Unit: "V"}, {Name: "Current", Unit: "A"}, {Name: "Power absorbed", Unit: "W"}}, rows))
	if len(devices) > 0 {
		r.Add(op.TableView("Transistors", []op.Column{{Name: "Part"}, {Name: "Model"}, {Name: "Vbe or Vgs", Unit: "V"}, {Name: "Vce or Vds", Unit: "V"}, {Name: "Base current", Unit: "A"}, {Name: "Ic or Id", Unit: "A"}, {Name: "gm", Unit: "S"}, {Name: "Region"}}, devices))
	}
	v, err := first(out)
	if err != nil {
		return nil, err
	}
	r.Set("output", op.M(v, out.Unit, out.Name))
	r.Set("power_supplied", op.M(supplied, "W", "Net power delivered by the sources"))
	return r, nil
}}

func (c *Circuit) modelType(name string) string {
	for _, m := range c.Models {
		if m.Name == name {
			return m.Type
		}
	}
	return ""
}

func bjtRegion(c *Circuit, p *Component, vbe, vbc float64) string {
	if c.modelType(p.Model) == "PNP" {
		vbe, vbc = -vbe, -vbc
	}
	switch {
	case vbe > 0.4 && vbc > 0.4:
		return "saturation"
	case vbe > 0.4:
		return "active"
	case vbc > 0.4:
		return "reverse active"
	}
	return "cutoff"
}

func mosRegion(vgs, vds, vth float64, kind string) string {
	if kind == "PMOS" {
		vgs, vds, vth = -vgs, -vds, -vth
	}
	switch {
	case math.IsNaN(vth):
		return ""
	case vgs <= vth:
		return "cutoff"
	case vds < vgs-vth:
		return "triode"
	}
	return "saturation"
}

var opDCSweep = op.Func{S: op.Spec{
	ID: "circuit.dc", Domain: domain, Title: "DC sweep", Needs: []string{"ngspice"},
	Summary: "Steps a voltage or current source and solves the operating point at each value: transfer curves and I-V curves.",
	Params: circuitFields(
		schema.R("source", schema.Str("Source to sweep").Doc("Reference of a V or I part, such as V1.")),
		schema.R("from", &schema.Schema{Type: schema.Any, Title: "From", Description: "V or A, depending on the source."}),
		schema.R("to", &schema.Schema{Type: schema.Any, Title: "To"}),
		schema.F("points", schema.Int("Points").With(201.0).Range(2, 20001)),
		schema.F("threshold", &schema.Schema{Type: schema.Any, Title: "Threshold", Description: "Optional level of the output; reports the source value where the output first crosses it.", Advanced: true}),
	),
	Metrics: []op.MetricDoc{
		{Name: "output_start", Description: "Output at the first source value."},
		{Name: "output_end", Description: "Output at the last source value."},
		{Name: "output_min", Description: "Smallest output."},
		{Name: "output_max", Description: "Largest output."},
		{Name: "max_slope", Description: "Steepest change of the output per change of the source (largest magnitude, with its sign)."},
		{Name: "source_at_max_slope", Description: "Source value where that happens."},
		{Name: "source_at_threshold", Description: "Source value where the output first crosses the threshold."},
	},
	Assumptions: assume("Each point is a steady state; a circuit with two stable states may jump between them."),
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := load(env)
	if err != nil {
		return nil, err
	}
	src := c.part(strings.TrimSpace(env.Str("source")))
	if src == nil || (src.Kind != "V" && src.Kind != "I") {
		return nil, fmt.Errorf("source: %q is not a voltage or current source of this circuit", clip(env.Str("source"), 40))
	}
	unit := valueUnit[src.Kind]
	from, err := quantity(env.Params["from"], unit)
	if err != nil {
		return nil, fmt.Errorf("from: %w", err)
	}
	to, err := quantity(env.Params["to"], unit)
	if err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	if from == to {
		return nil, errors.New("from and to are the same")
	}
	out, err := c.output(env.Str("output"))
	if err != nil {
		return nil, err
	}
	var threshold *float64
	if v := env.Params["threshold"]; v != nil && v != "" {
		x, err := quantity(v, out.Unit)
		if err != nil {
			return nil, fmt.Errorf("threshold: %w", err)
		}
		threshold = &x
	}
	list, err := c.signals(env, out)
	if err != nil {
		return nil, err
	}
	if err := c.checkDC(); err != nil {
		return nil, err
	}
	n := env.Int("points")
	inc := (to - from) / float64(n-1)
	// The stop value is nudged by a part in a million of a step so that
	// rounding cannot drop the last point.
	card := fmt.Sprintf(".dc %s %s %s %s", src.Ref, num(from), num(to+inc*1e-6), num(inc))
	s, err := simulate(ctx, env, c, card, false, 0, float64(n), savesFor(list))
	if err != nil {
		return nil, err
	}
	x := reals(s.p.Data[0])
	if len(x) != n {
		return nil, fmt.Errorf("ngspice returned %d of %d points (see the log)", len(x), n)
	}
	r := s.res
	cols, err := s.plot(r, "DC sweep", op.Axis{Label: src.Ref, Unit: unit}, x, list)
	if err != nil {
		return nil, err
	}
	if err := writeCSV(env, column{src.Ref + " (" + unit + ")", x}, cols); err != nil {
		return nil, err
	}
	y := cols[0].data
	lo, hi := y[0], y[0]
	slope, at := 0.0, x[0]
	for i := range y {
		lo, hi = math.Min(lo, y[i]), math.Max(hi, y[i])
		if i > 0 {
			if g := (y[i] - y[i-1]) / (x[i] - x[i-1]); math.Abs(g) > math.Abs(slope) {
				slope, at = g, (x[i]+x[i-1])/2
			}
		}
	}
	r.Set("output_start", op.M(y[0], out.Unit, out.Name+" at the first point"))
	r.Set("output_end", op.M(y[n-1], out.Unit, out.Name+" at the last point"))
	r.Set("output_min", op.M(lo, out.Unit, "Smallest "+out.Name))
	r.Set("output_max", op.M(hi, out.Unit, "Largest "+out.Name))
	r.Set("max_slope", op.M(slope, ratioUnit(out.Unit, unit), "Steepest d "+out.Name+" / d "+src.Ref))
	r.Set("source_at_max_slope", op.M(at, unit, src.Ref+" where the slope is steepest"))
	if threshold != nil {
		found := false
		for i := 1; i < n && !found; i++ {
			if (y[i-1]-*threshold)*(y[i]-*threshold) <= 0 && y[i] != y[i-1] {
				r.Set("source_at_threshold", op.M(interpX(x[i-1], y[i-1], x[i], y[i], *threshold), unit, src.Ref+" where "+out.Name+" first crosses the threshold"))
				found = true
			}
		}
		if !found {
			r.Warnings = append(r.Warnings, out.Name+" never crosses the threshold in this sweep")
		}
	}
	return r, nil
}}

// ratioUnit names output per input: a plain ratio, ohm or siemens.
func ratioUnit(out, in string) string {
	switch {
	case out == in:
		return ""
	case out == "V":
		return "ohm"
	}
	return "S"
}

// plot evaluates the signals and draws voltages and currents, each kind on
// its own axis.
func (s *solution) plot(r *op.Result, title string, x op.Axis, xs []float64, list []signal) ([]column, error) {
	p := &op.Plot{X: x, Y: op.Axis{Label: "Voltage", Unit: "V"}}
	if list[0].Unit == "A" {
		p.Y = op.Axis{Label: "Current", Unit: "A"}
	}
	var cols []column
	for _, sig := range list {
		v, err := s.eval(sig)
		if err != nil {
			return nil, err
		}
		y := reals(v)
		ser := op.Line(sig.Name, xs, y)
		if sig.Unit != p.Y.Unit {
			ser.Axis = "y2"
			ser.Unit = sig.Unit
			label := map[string]string{"A": "Current", "V": "Voltage"}[sig.Unit]
			p.Y2 = &op.Axis{Label: label, Unit: sig.Unit}
		}
		p.Series = append(p.Series, ser)
		cols = append(cols, column{sig.Name + " (" + sig.Unit + ")", y})
	}
	r.Add(op.View{Type: op.ViewPlot, Title: title, Plot: p}, s.c.table())
	return cols, nil
}

var opTransient = op.Func{S: op.Spec{
	ID: "circuit.tran", Domain: domain, Title: "Transient", Needs: []string{"ngspice"},
	Summary: "Voltages and currents over time, with step-response measurements when one source steps.",
	Params: circuitFields(
		schema.R("stop", schema.Qty("Stop time", "s").Pos()),
		schema.F("step", schema.Qty("Largest time step", "s").Pos().Doc("ngspice chooses its own steps below this. Default: stop / 1000. Use at most 1/50 of the fastest period you care about.")),
		schema.F("start", schema.Qty("Record from", "s").With(0.0).AtLeast(0).Adv()),
		schema.F("initial_conditions", schema.Bool("Start from initial conditions").Doc("Skip the operating point and start from each part's initial value (0 when not given).").Adv()),
		schema.F("method", schema.Pick("Integration", "trap", "gear").Adv()),
	),
	Metrics: []op.MetricDoc{
		{Name: "final", Description: "Output at the end."},
		{Name: "max", Description: "Largest output."},
		{Name: "time_of_max", Unit: "s", Description: "When that happens."},
		{Name: "min", Description: "Smallest output."},
		{Name: "peak_to_peak", Description: "max - min."},
		{Name: "mean", Description: "Time average over the recorded window."},
		{Name: "rms", Description: "Root mean square over the recorded window."},
		{Name: "overshoot", Unit: "%", Description: "Step only: how far the output passes its final value, as a share of the step."},
		{Name: "rise_time", Unit: "s", Description: "Step only: 10 % to 90 %."},
		{Name: "settling_time", Unit: "s", Description: "Step only: from the step until the output stays within 2 % of its final value."},
		{Name: "ringing_frequency", Unit: "Hz", Description: "Step only: damped oscillation frequency, when it rings."},
		{Name: "damping_ratio", Description: "Step only: from the decay of successive swings; meaningful for a second-order response."},
	},
	Assumptions: assume("Starts from the DC operating point at t = 0 unless initial conditions are requested."),
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := load(env)
	if err != nil {
		return nil, err
	}
	stop, start, dt := env.Float("stop"), env.Float("start"), env.Float("step")
	if dt == 0 {
		dt = stop / 1000
	}
	if start >= stop {
		return nil, errors.New("start must be before stop")
	}
	if stop/dt > maxSteps {
		return nil, fmt.Errorf("stop / step is %.0f; at most %d steps", stop/dt, maxSteps)
	}
	for _, p := range c.Components {
		if p.Waveform == "sine" && p.Frequency*dt > 0.1 {
			c.Warnings = append(c.Warnings, fmt.Sprintf("%s has fewer than 10 time steps per period; use a smaller step", p.Ref))
		}
	}
	out, err := c.output(env.Str("output"))
	if err != nil {
		return nil, err
	}
	list, err := c.signals(env, out)
	if err != nil {
		return nil, err
	}
	uic := env.Bool("initial_conditions")
	if !uic {
		if err := c.checkDC(); err != nil {
			return nil, err
		}
		for _, p := range c.Components {
			if p.HasInitial {
				c.Warnings = append(c.Warnings, p.Ref+" has an initial condition that is not used; turn on initial_conditions to start from it")
			}
		}
	}
	card := fmt.Sprintf(".options method=%s\n.tran %s %s %s %s", env.Str("method"), num(dt), num(stop), num(start), num(dt))
	if uic {
		card += " uic"
	}
	s, err := simulate(ctx, env, c, card, true, stop, 1.2*(stop-start)/dt, savesFor(list))
	if err != nil {
		return nil, err
	}
	t := reals(s.p.Data[0])
	n := len(t)
	if n < 3 || t[n-1] < stop*(1-1e-6) {
		return nil, fmt.Errorf("ngspice stopped at t = %s s, before the requested end (see the log)", num(t[n-1]))
	}
	r := s.res
	cols, err := s.plot(r, "Transient", op.Axis{Label: "Time", Unit: "s"}, t, list)
	if err != nil {
		return nil, err
	}
	if err := writeCSV(env, column{"time (s)", t}, cols); err != nil {
		return nil, err
	}
	y := cols[0].data
	iMax, iMin := 0, 0
	for i := range y {
		if y[i] > y[iMax] {
			iMax = i
		}
		if y[i] < y[iMin] {
			iMin = i
		}
	}
	tMax, vMax := vertex(t, y, iMax)
	_, vMin := vertex(t, y, iMin)
	// A parabola across a corner can overshoot it; keep the sample then.
	if vMax-y[iMax] > 1e-3*(y[iMax]-y[iMin]) {
		tMax, vMax = t[iMax], y[iMax]
	}
	if y[iMin]-vMin > 1e-3*(y[iMax]-y[iMin]) {
		vMin = y[iMin]
	}
	width := t[n-1] - t[0]
	r.Set("final", op.M(y[n-1], out.Unit, out.Name+" at the end"))
	r.Set("max", op.M(vMax, out.Unit, "Largest "+out.Name))
	r.Set("time_of_max", op.M(tMax, "s", "Time of the maximum"))
	r.Set("min", op.M(vMin, out.Unit, "Smallest "+out.Name))
	r.Set("peak_to_peak", op.M(vMax-vMin, out.Unit, "Largest minus smallest"))
	r.Set("mean", op.M(integrate(t, y, func(v float64) float64 { return v })/width, out.Unit, "Time average"))
	r.Set("rms", op.M(math.Sqrt(integrate(t, y, func(v float64) float64 { return v * v })/width), out.Unit, "Root mean square"))
	if t0, ok := c.singleStep(); ok && t0 >= start {
		if st, ok := measureStep(t, y, t0); ok {
			r.Set("overshoot", op.M(100*st.Overshoot, "%", "Past the final value, share of the step"))
			if !math.IsNaN(st.Rise) {
				r.Set("rise_time", op.M(st.Rise, "s", "10 % to 90 %"))
			}
			if st.Settled {
				r.Set("settling_time", op.M(st.Settling, "s", "Until within 2 % for good"))
			} else {
				r.Warnings = append(r.Warnings, "the output has not settled at the stop time, so step measurements are relative to its last value; simulate longer")
			}
			if st.Swings > 0 {
				r.Set("ringing_frequency", op.M(st.RingFrequency, "Hz", "Damped oscillation frequency"))
				r.Set("damping_ratio", op.M(st.DampRatio, "", "From the decay of successive swings, for a second-order response"))
			}
		}
	}
	return r, nil
}}

// singleStep reports the step time when exactly one source steps and all
// others are constant.
func (c *Circuit) singleStep() (float64, bool) {
	t0, n := 0.0, 0
	for _, p := range c.Components {
		switch p.Waveform {
		case "step":
			n++
			t0 = p.Delay
		case "pulse", "sine":
			return 0, false
		}
	}
	return t0, n == 1
}

var opAC = op.Func{S: op.Spec{
	ID: "circuit.ac", Domain: domain, Title: "Frequency response", Needs: []string{"ngspice"},
	Summary: "Small-signal gain and phase over frequency, with the peak and the -3 dB points.",
	Params: circuitFields(
		schema.R("start", schema.Qty("From", "Hz").Pos()),
		schema.R("stop", schema.Qty("To", "Hz").Pos()),
		schema.F("points", schema.Int("Points per decade").With(200.0).Range(1, 20000).Doc("For a linear scale: the total number of points.")),
		schema.F("scale", schema.Pick("Scale", "decade", "linear")),
		schema.F("source", schema.Str("Input source").Doc("The V or I part that carries the input. Default: the one with an AC magnitude, or the only source. It gets magnitude 1 when it has none.")),
		schema.F("reference", schema.Pick("-3 dB reference", "peak", "low end", "high end").Doc("The level that the -3 dB points are measured from: the maximum, or the gain at either end of the sweep.")),
	),
	Metrics: []op.MetricDoc{
		{Name: "peak_frequency", Unit: "Hz", Description: "Where the gain is largest, when that is inside the sweep: the resonance of a resonant circuit."},
		{Name: "peak_gain", Unit: "dB", Description: "Largest gain. Decibels of output over input, 20 log10 of the ratio."},
		{Name: "gain_low", Unit: "dB", Description: "Gain at the lowest frequency."},
		{Name: "gain_high", Unit: "dB", Description: "Gain at the highest frequency."},
		{Name: "f_3db_low", Unit: "Hz", Description: "Lower -3 dB point around the peak."},
		{Name: "f_3db_high", Unit: "Hz", Description: "Upper -3 dB point around the peak: the cutoff of a low-pass."},
		{Name: "bandwidth", Unit: "Hz", Description: "f_3db_high - f_3db_low, when both exist."},
		{Name: "quality_factor", Description: "peak_frequency / bandwidth, when both exist."},
		{Name: "phase_at_peak", Unit: "deg", Description: "Phase of the output relative to the input at the peak."},
	},
	Assumptions: assume("Linearised about the DC operating point: no clipping, slewing or distortion.", "Gain is the output divided by the AC amplitude of the input source."),
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	c, err := load(env)
	if err != nil {
		return nil, err
	}
	src, err := c.acSource(env.Str("source"))
	if err != nil {
		return nil, err
	}
	out, err := c.output(env.Str("output"))
	if err != nil {
		return nil, err
	}
	list, err := c.signals(env, out)
	if err != nil {
		return nil, err
	}
	f0, f1, n := env.Float("start"), env.Float("stop"), env.Float("points")
	if f1 <= f0 {
		return nil, errors.New("stop must be above start")
	}
	total := n
	card := fmt.Sprintf(".ac lin %s %s %s", num(n), num(f0), num(f1))
	if env.Str("scale") == "decade" {
		total = n * math.Log10(f1/f0)
		card = fmt.Sprintf(".ac dec %s %s %s", num(n), num(f0), num(f1))
	}
	if total < 4 || total > maxSteps {
		return nil, fmt.Errorf("the sweep has %.0f points; use 4 to %d", total, maxSteps)
	}
	if err := c.checkDC(); err != nil {
		return nil, err
	}
	s, err := simulate(ctx, env, c, card, false, 0, 2*total, nil)
	if err != nil {
		return nil, err
	}
	s.ac, s.freq = true, reals(s.p.Data[0])
	r := s.res
	in := cmplx.Rect(src.AC, src.ACPhase*math.Pi/180)
	unit := valueUnit[src.Kind]
	gain := &op.Plot{X: op.Axis{Label: "Frequency", Unit: "Hz", Log: env.Str("scale") == "decade"}, Y: op.Axis{Label: "Gain", Unit: "dB"}}
	phase := &op.Plot{X: gain.X, Y: op.Axis{Label: "Phase", Unit: "deg"}}
	var cols []column
	var db0, ph0 []float64
	for k, sig := range list {
		v, err := s.eval(sig)
		if err != nil {
			return nil, err
		}
		db, ph := make([]float64, len(v)), make([]float64, len(v))
		for i := range v {
			h := v[i] / in
			db[i], ph[i] = 20*math.Log10(cmplx.Abs(h)), cmplx.Phase(h)*180/math.Pi
		}
		unwrap(ph)
		if k == 0 {
			db0, ph0 = db, ph
		}
		gain.Series = append(gain.Series, op.Line(sig.Name, s.freq, db))
		phase.Series = append(phase.Series, op.Line(sig.Name, s.freq, ph))
		cols = append(cols, column{sig.Name + " gain (dB)", db}, column{sig.Name + " phase (deg)", ph})
	}
	r.Add(op.View{Type: op.ViewPlot, Title: "Gain", Plot: gain}, op.View{Type: op.ViewPlot, Title: "Phase", Plot: phase}, c.table())
	if err := writeCSV(env, column{"frequency (Hz)", s.freq}, cols); err != nil {
		return nil, err
	}
	for _, v := range db0 {
		if math.IsInf(v, 0) || math.IsNaN(v) {
			r.Warnings = append(r.Warnings, out.Name+" is exactly zero at some frequencies, so no gain is reported; is it connected to "+src.Ref+"?")
			return r, nil
		}
	}
	dbNote := ""
	if out.Unit != unit {
		dbNote = " (0 dB is 1 " + ratioUnit(out.Unit, unit) + ")"
	}
	b := measureBand(s.freq, db0, env.Str("reference"))
	last := len(db0) - 1
	r.Set("peak_gain", op.M(b.PeakDB, "dB", "Largest gain of "+out.Name+dbNote))
	r.Set("gain_low", op.M(db0[0], "dB", "Gain at the lowest frequency"+dbNote))
	r.Set("gain_high", op.M(db0[last], "dB", "Gain at the highest frequency"+dbNote))
	if b.Interior {
		r.Set("peak_frequency", op.M(b.PeakF, "Hz", "Frequency of the largest gain"))
		for i := 1; i <= last; i++ {
			if s.freq[i] >= b.PeakF {
				lf := math.Log(b.PeakF/s.freq[i-1]) / math.Log(s.freq[i]/s.freq[i-1])
				r.Set("phase_at_peak", op.M(ph0[i-1]+lf*(ph0[i]-ph0[i-1]), "deg", "Phase at the peak"))
				break
			}
		}
	}
	if !math.IsNaN(b.Low) {
		r.Set("f_3db_low", op.M(b.Low, "Hz", "Lower -3 dB point"))
	}
	if !math.IsNaN(b.High) {
		r.Set("f_3db_high", op.M(b.High, "Hz", "Upper -3 dB point"))
	}
	if !math.IsNaN(b.Low) && !math.IsNaN(b.High) {
		r.Set("bandwidth", op.M(b.High-b.Low, "Hz", "Between the -3 dB points"))
		if b.Interior {
			r.Set("quality_factor", op.M(b.PeakF/(b.High-b.Low), "", "Peak frequency over bandwidth"))
		}
		if b.PointsInBand < 12 {
			r.Warnings = append(r.Warnings, "only a few points lie inside the -3 dB band, so the peak and bandwidth are rough; use more points")
		}
	}
	return r, nil
}}

// acSource picks the input of a frequency response and gives it magnitude 1
// when nothing in the circuit has an AC magnitude.
func (c *Circuit) acSource(ref string) (*Component, error) {
	var sources, driven []*Component
	for i := range c.Components {
		if p := &c.Components[i]; p.Kind == "V" || p.Kind == "I" {
			sources = append(sources, p)
			if p.AC > 0 {
				driven = append(driven, p)
			}
		}
	}
	var pick *Component
	switch {
	case ref != "":
		if pick = c.part(strings.TrimSpace(ref)); pick == nil || (pick.Kind != "V" && pick.Kind != "I") {
			return nil, fmt.Errorf("source: %q is not a voltage or current source of this circuit", clip(ref, 40))
		}
	case len(driven) == 1:
		pick = driven[0]
	case len(driven) == 0 && len(sources) == 1:
		pick = sources[0]
	default:
		return nil, errors.New("choose the input: set source to the V or I part that carries the signal")
	}
	if pick.AC == 0 {
		pick.AC = 1
	}
	for _, p := range driven {
		if p != pick {
			c.Warnings = append(c.Warnings, p.Ref+" also has an AC magnitude; the gain divides by "+pick.Ref+" only")
		}
	}
	return pick, nil
}
