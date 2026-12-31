package electronics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
)

// params writes a component the way the components parameter takes it.
func (p Component) params() map[string]any {
	m := map[string]any{"ref": p.Ref, "kind": p.Kind}
	for i, n := range p.N {
		m[fmt.Sprintf("n%d", i+1)] = n
	}
	set := func(k string, v float64) {
		if v != 0 {
			m[k] = v
		}
	}
	if _, ok := valueUnit[p.Kind]; ok && p.hasValue {
		m["value"] = p.Value
	}
	if p.Model != "" {
		m["model"] = p.Model
	}
	if p.HasInitial {
		m["initial"] = p.Initial
	}
	if p.Kind == "V" || p.Kind == "I" {
		m["waveform"] = p.Waveform
	}
	switch p.Waveform {
	case "pulse":
		m["low"], m["high"] = p.Low, p.High
		set("fall", p.Fall)
		set("width", p.Width)
		set("period", p.Period)
	case "sine":
		m["offset"], m["amplitude"], m["frequency"] = p.Offset, p.Amplitude, p.Frequency
		set("damping", p.Damping)
		set("phase", p.Turn)
	}
	set("rise", p.Rise)
	set("delay", p.Delay)
	set("ac", p.AC)
	set("ac_phase", p.ACPhase)
	if p.Kind == "M" {
		set("w", p.W)
		set("l", p.L)
	}
	return m
}

func (c *Circuit) params() []any {
	out := make([]any, len(c.Components))
	for i, p := range c.Components {
		out[i] = p.params()
	}
	return out
}

func modelsParam(models []Model) []any {
	out := []any{}
	for _, m := range models {
		p := map[string]any{}
		for k, v := range m.Params {
			p[k] = v
		}
		out = append(out, map[string]any{"name": m.Name, "type": m.Type, "params": p})
	}
	return out
}

var opImport = op.Func{S: op.Spec{
	ID: "circuit.import", Domain: domain, Title: "Read a netlist",
	Summary: "Reads a SPICE netlist with the supported subset and lists its components, without running anything. Writes components.json for use in a study.",
	Params:  schema.Obj(schema.R("netlist", schema.FilePath("Netlist", ".cir", ".sp", ".spice", ".net", ".ckt"))),
	Metrics: []op.MetricDoc{
		{Name: "components", Description: "Number of parts."},
		{Name: "nodes", Description: "Number of nodes besides ground."},
	},
}, F: func(_ context.Context, env *op.Env) (*op.Result, error) {
	file := env.Str("netlist")
	data, err := env.Read(file, 4<<20)
	if err != nil {
		return nil, err
	}
	c, models, err := parseNetlist(string(data))
	if err == nil {
		c.Temperature = 27
		err = c.finish(models)
	}
	if err != nil {
		var le *LineError
		if errors.As(err, &le) {
			return &op.Result{Diagnostics: []op.Diagnostic{{Severity: "error", Message: le.Msg, File: file, Line: le.Line}}}, fmt.Errorf("%s: %w", path.Base(file), err)
		}
		return nil, err
	}
	r := &op.Result{Warnings: c.Warnings}
	r.Set("components", op.M(float64(len(c.Components)), "", "Parts"))
	r.Set("nodes", op.M(float64(len(c.Nodes())), "", "Nodes besides ground"))
	b, err := json.MarshalIndent(map[string]any{"components": c.params(), "models": modelsParam(models)}, "", "  ")
	if err != nil {
		return nil, err
	}
	if _, err := env.Write("components.json", append(b, '\n')); err != nil {
		return nil, err
	}
	r.Add(c.table(), op.View{Type: op.ViewText, Title: "Netlist Crimson will simulate", Text: c.netlist(".op", false, 0, 1e-4, nil)})
	return r, nil
}}

var opDeck = op.Func{S: op.Spec{
	ID: "circuit.deck", Domain: domain, Title: "Run a complete SPICE deck", Risk: op.Code, Needs: []string{"ngspice"},
	Summary: "Runs a user's own ngspice deck, control block included, and plots what it saved. A deck can run shell commands, so this needs approval.",
	Params: schema.Obj(
		schema.R("netlist", schema.FilePath("Deck", ".cir", ".sp", ".spice", ".net", ".ckt")),
		schema.F("files", schema.ArrayOf("Files the deck includes", schema.FilePath("File")).Doc("Libraries and data that .include, .lib or a source refer to. They are copied to the same relative paths.")),
	),
	Metrics: []op.MetricDoc{
		{Name: "plots", Description: "Number of result sets in the raw file."},
		{Name: "final_<signal>", Description: "Last value of each saved signal of the last transient or DC result, or its operating point (at most 60)."},
	},
	Assumptions: []string{"The deck is run as written; Crimson checks neither its models nor its settings."},
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	deck, err := env.Input("netlist")
	if err != nil {
		return nil, err
	}
	raw, log, err := runDeck(ctx, env, "ngspice", deck)
	r := &op.Result{Diagnostics: log.diagnostics(env.Str("netlist"))}
	if err != nil {
		if d := log.firstError(); d != "" && ctx.Err() == nil {
			err = fmt.Errorf("ngspice: %s\n%w", d, err)
		}
		return r, err
	}
	if log.singular != "" {
		r.Warnings = append(r.Warnings, "ngspice reported a "+log.singular+"; the numbers may be meaningless")
	}
	if len(log.found) > 0 {
		r.Warnings = append(r.Warnings, "ngspice printed errors although it finished; read the log")
	}
	if len(raw) == 0 {
		r.Warnings = append(r.Warnings, "the deck saved nothing to the raw file; files it wrote itself are listed as artifacts")
		r.Set("plots", op.M(0, "", "Result sets"))
		return r, nil
	}
	plots, err := parseRaw(raw)
	if err != nil {
		return r, err
	}
	r.Set("plots", op.M(float64(len(plots)), "", "Result sets"))
	for i, p := range plots {
		if i < 12 {
			r.Add(deckView(p))
		}
	}
	if p := plots[len(plots)-1]; !p.Complex && len(p.Data[0]) > 0 {
		from := 1
		if len(p.Data[0]) == 1 {
			from = 0
		}
		for v := from; v < len(p.Vars) && v < 60; v++ {
			d := p.Data[v]
			r.Set("final_"+metricName(p.Vars[v].Name), op.M(real(d[len(d)-1]), spiceUnit(p.Vars[v].Type), p.Vars[v].Name))
		}
	}
	return r, nil
}}

func metricName(s string) string {
	return strings.Trim(notNode.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

func spiceUnit(kind string) string {
	return map[string]string{"voltage": "V", "current": "A", "time": "s", "frequency": "Hz", "admittance": "S", "charge": "C", "capacitance": "F", "power": "W"}[kind]
}

func deckView(p *rawPlot) op.View {
	name := clip(p.Name, 80)
	if len(p.Data[0]) == 1 {
		rows := [][]any{}
		for v := range p.Vars {
			if v < 500 {
				rows = append(rows, []any{p.Vars[v].Name, real(p.Data[v][0]), spiceUnit(p.Vars[v].Type)})
			}
		}
		return op.TableView(name, []op.Column{{Name: "Signal"}, {Name: "Value"}, {Name: "Unit"}}, rows)
	}
	x := reals(p.Data[0])
	plot := &op.Plot{X: op.Axis{Label: clip(p.Vars[0].Name, 40), Unit: spiceUnit(p.Vars[0].Type)}}
	if p.Complex {
		plot.X.Log = x[0] > 0
		plot.Y = op.Axis{Label: "Magnitude", Log: true}
	}
	for v := 1; v < len(p.Vars) && v <= 12; v++ {
		y := reals(p.Data[v])
		if p.Complex {
			for i, z := range p.Data[v] {
				y[i] = math.Hypot(real(z), imag(z))
			}
		}
		unit := spiceUnit(p.Vars[v].Type)
		s := op.Line(p.Vars[v].Name, x, y)
		switch {
		case v == 1:
			plot.Y.Unit = unit
		case unit != plot.Y.Unit:
			s.Axis, s.Unit = "y2", unit
			if plot.Y2 == nil {
				plot.Y2 = &op.Axis{Unit: unit, Log: p.Complex}
			}
		}
		plot.Series = append(plot.Series, s)
	}
	return op.View{Type: op.ViewPlot, Title: name, Plot: plot}
}

// Older circuit files.

func isJSON(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".json") }

func isNetlist(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cir", ".sp", ".spice":
		return true
	}
	return false
}

// convertCircuitJSON reads the circuit document of the prototype and of the
// first Go version. Any other JSON file is left alone.
func convertCircuitJSON(file string, data []byte) (*study.Study, error) {
	var d struct {
		Version    int    `json:"version"`
		Title      string `json:"title"`
		Components []struct {
			Ref        string      `json:"ref"`
			Kind       string      `json:"kind"`
			N1         string      `json:"n1"`
			N2         string      `json:"n2"`
			Value      json.Number `json:"value"`
			SourceMode string      `json:"sourceMode"`
		} `json:"components"`
		Duration *float64 `json:"duration"`
		TimeStep *float64 `json:"timeStep"`
		Probes   []string `json:"probes"`
		Sweep    *struct {
			Param string  `json:"param"`
			Start float64 `json:"start"`
			Stop  float64 `json:"stop"`
			Count int     `json:"count"`
		} `json:"sweep"`
	}
	named := strings.HasSuffix(strings.ToLower(file), "circuit.json")
	if err := json.Unmarshal(data, &d); err != nil {
		if named {
			return nil, fmt.Errorf("not a circuit file: %w", err)
		}
		return nil, nil
	}
	known := len(d.Components) > 0
	for _, p := range d.Components {
		known = known && p.Kind != "" && p.N1 != "" && p.N2 != ""
	}
	if !known {
		if named {
			return nil, errors.New("the circuit has no components")
		}
		return nil, nil
	}
	stop, step := 0.02, 1e-4
	if d.Duration != nil && *d.Duration != 0 {
		stop = *d.Duration
	}
	if d.TimeStep != nil && *d.TimeStep != 0 {
		step = *d.TimeStep
	}
	if !(stop > 0) || !(step > 0) {
		return nil, errors.New("the transient stop time and step must be positive")
	}
	c := &Circuit{Temperature: 27}
	for i, old := range d.Components {
		kind := strings.ToUpper(strings.TrimSpace(old.Kind))
		if !strings.Contains("RLCV", kind) || len(kind) != 1 {
			return nil, fmt.Errorf("component %d: old circuits only have R, L, C and V, not %q", i+1, clip(old.Kind, 20))
		}
		v, err := old.Value.Float64()
		if err != nil {
			return nil, fmt.Errorf("component %d: bad value", i+1)
		}
		p := Component{Ref: old.Ref, Kind: kind, N: []string{old.N1, old.N2}, Value: v, hasValue: true}
		if p.Ref == "" {
			p.Ref = fmt.Sprintf("%s%d", kind, i+1)
		}
		if kind == "V" {
			p.Waveform = "step"
			if old.SourceMode == "dc" {
				p.Waveform = "dc"
			}
		}
		c.Components = append(c.Components, p)
	}
	if err := c.finish(nil); err != nil {
		return nil, err
	}
	title := d.Title
	if title == "" {
		title = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(path.Base(file), ".json"), "circuit"), ".")
		title = strings.TrimSuffix(title, ".crimson-")
		if title == "" {
			title = "Circuit"
		}
	}
	s := &study.Study{Format: study.Format, Title: title, Description: "Converted from " + file + ".", Operation: "circuit.tran",
		Params: map[string]any{"components": c.params(), "stop": stop, "step": step}}
	if len(d.Probes) > 0 {
		list := []any{}
		for _, p := range d.Probes {
			sig, err := c.signal(p)
			if err != nil {
				return nil, fmt.Errorf("probe: %w", err)
			}
			list = append(list, sig.Name)
		}
		s.Params["signals"] = list
		s.Params["output"] = list[0]
	}
	if w := d.Sweep; w != nil && w.Param != "" {
		s.Sweep = &study.Sweep{Param: w.Param, From: w.Start, To: w.Stop, Steps: w.Count}
		switch w.Param {
		case "duration":
			s.Sweep.Param = "stop"
		case "timeStep":
			s.Sweep.Param = "step"
		}
	}
	if _, _, err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

// convertNetlist makes a study that points at a .cir file when the file uses
// only the supported subset and names an analysis.
func convertNetlist(file string, data []byte) (*study.Study, error) {
	c, models, err := parseNetlist(string(data))
	if err == nil {
		err = c.finish(models)
	}
	if err != nil {
		return nil, err
	}
	title, _, _ := strings.Cut(string(data), "\n")
	title = clip(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(title), "*")), 100)
	if title == "" {
		title = path.Base(file)
	}
	s := &study.Study{Format: study.Format, Title: title, Description: "Uses " + file + ".", Operation: "circuit.op", Params: map[string]any{"netlist": file}}
	h := c.Hints
	switch {
	case h.HasTran:
		s.Operation = "circuit.tran"
		s.Params["stop"], s.Params["step"] = h.TranStop, h.TranStep
		if h.TranStart > 0 {
			s.Params["start"] = h.TranStart
		}
	case h.HasAC:
		s.Operation = "circuit.ac"
		s.Params["start"], s.Params["stop"], s.Params["points"] = h.ACStart, h.ACStop, h.ACPoints
		switch h.ACScale {
		case "lin":
			s.Params["scale"] = "linear"
		case "oct":
			s.Params["points"] = math.Ceil(h.ACPoints * math.Log2(10))
		}
	case h.HasDC:
		s.Operation = "circuit.dc"
		s.Params["source"], s.Params["from"], s.Params["to"] = h.DCSource, h.DCFrom, h.DCTo
		if h.DCStep != 0 {
			if n := math.Round(math.Abs((h.DCTo-h.DCFrom)/h.DCStep)) + 1; n >= 2 && n <= 20001 {
				s.Params["points"] = n
			}
		}
	}
	if _, _, err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}
