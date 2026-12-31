package electronics

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/units"
)

// Bounds on what one analysis may ask for.
const (
	maxComponents = 1000
	maxSteps      = 500_000
	maxSamples    = 30_000_000 // points times saved signals
)

// Component is one checked part. Terminals follow SPICE order.
type Component struct {
	Ref   string
	Kind  string // R L C V I D Q M OPAMP
	N     []string
	Value float64
	Model string

	Initial    float64 // C volts, L amps
	HasInitial bool

	Waveform                                                   string // dc, step, pulse, sine
	AC, ACPhase                                                float64
	Low, High, Offset, Amplitude                               float64
	Delay, Rise, Fall, Width, Period, Frequency, Damping, Turn float64
	W, L                                                       float64
	hasValue                                                   bool
}

// Circuit is a checked circuit, ready to be written as a netlist.
type Circuit struct {
	Components  []Component
	Models      []Model // only the ones in use
	Temperature float64 // degC
	Warnings    []string
	Hints       Hints // analyses named by an imported netlist
}

// Hints carries the analysis settings of an imported file.
type Hints struct {
	OP                    bool
	TranStep, TranStop    float64
	TranStart             float64
	ACScale               string
	ACPoints              float64
	ACStart, ACStop       float64
	DCSource              string
	DCFrom, DCTo, DCStep  float64
	HasTran, HasAC, HasDC bool
}

var kindTerminals = map[string]int{"R": 2, "L": 2, "C": 2, "V": 2, "I": 2, "D": 2, "Q": 3, "M": 4, "OPAMP": 3}
var valueUnit = map[string]string{"R": "ohm", "L": "H", "C": "F", "V": "V", "I": "A", "OPAMP": "V/V"}

func componentSchema() *schema.Schema {
	any := func(title string) *schema.Schema { return &schema.Schema{Type: schema.Any, Title: title} }
	src := func(title, unit string) *schema.Schema { return schema.Qty(title, unit).Adv() }
	return schema.Obj(
		schema.R("ref", schema.Str("Reference").Doc("Unique name that starts with the SPICE letter of the kind: R1, C2, Q3. An op-amp may use any name, such as U1.")),
		schema.R("kind", schema.Pick("Kind", "R", "L", "C", "V", "I", "D", "Q", "M", "OPAMP")),
		schema.R("n1", schema.Str("Node 1").Doc("0 or gnd is ground. V and I: positive terminal. D: anode. Q: collector. M: drain. OPAMP: non-inverting input.")),
		schema.R("n2", schema.Str("Node 2").Doc("V and I: negative terminal. D: cathode. Q: base. M: gate. OPAMP: inverting input.")),
		schema.F("n3", schema.Str("Node 3").Doc("Q: emitter. M: source. OPAMP: output (referred to ground).")),
		schema.F("n4", schema.Str("Node 4").Doc("M: bulk; the source node when empty.").Adv()),
		schema.F("value", any("Value").Doc("R in ohm, L in H, C in F, V in V, I in A, as a number or text such as \"4.7 uF\" or \"10k\" (M is mega). For V and I it is the DC value, and the height of a step. For OPAMP it is the open-loop gain (default 1e6).")),
		schema.F("model", schema.Str("Model").Doc("D, Q and M: "+builtinNames()+", or a name from models. Defaults: diode, npn, nmos.")),
		schema.F("waveform", schema.Pick("Waveform", "dc", "step", "pulse", "sine").Doc("V and I in a transient. step goes from 0 to value.")),
		schema.F("ac", schema.Num("AC magnitude").Doc("V and I: small-signal amplitude for the frequency response.").Adv()),
		schema.F("ac_phase", src("AC phase", "deg")),
		schema.F("low", any("Pulse low level").Adv()),
		schema.F("high", any("Pulse high level").Adv()),
		schema.F("offset", any("Sine offset").Adv()),
		schema.F("amplitude", any("Sine amplitude").Adv()),
		schema.F("frequency", src("Sine frequency", "Hz").Pos()),
		schema.F("phase", src("Sine phase", "deg")),
		schema.F("damping", src("Sine damping", "1/s").AtLeast(0)),
		schema.F("delay", src("Delay", "s").AtLeast(0)),
		schema.F("rise", src("Rise time", "s").Pos()),
		schema.F("fall", src("Fall time", "s").Pos()),
		schema.F("width", src("Pulse width", "s").Pos()),
		schema.F("period", src("Pulse period", "s").Pos()),
		schema.F("initial", any("Initial condition").Doc("C: volts, L: amps. Used only when a transient starts from initial conditions.").Adv()),
		schema.F("w", src("MOSFET width", "m").Pos()),
		schema.F("l", src("MOSFET length", "m").Pos()),
	)
}

func circuitFields(extra ...schema.Field) *schema.Schema {
	list := schema.ArrayOf("Components", componentSchema())
	list.MaxItems = maxComponents
	models := schema.ArrayOf("Extra models", schema.Obj(
		schema.R("name", schema.Str("Name")),
		schema.R("type", schema.Pick("Type", "D", "NPN", "PNP", "NMOS", "PMOS")),
		schema.F("params", schema.Obj().OpenObj().Doc("SPICE model parameters as plain numbers in SI units, such as {\"is\": 1e-14, \"n\": 1.1}.")),
	)).Adv()
	models.MaxItems = 200
	fields := []schema.Field{
		schema.F("components", list),
		schema.F("netlist", schema.FilePath("Netlist", ".cir", ".sp", ".spice", ".net", ".ckt").Doc("Instead of components: a SPICE netlist using the supported subset (R L C V I D Q M, ideal op-amps as E sources, .model). Nothing in the file is executed.")),
		schema.F("values", schema.Obj().OpenObj().Doc("Replace component values by reference, such as {\"R1\": \"2 kOhm\"}. Lets a sweep reach into a netlist file (values.R1).").Adv()),
		schema.F("models", models),
	}
	fields = append(fields, extra...)
	fields = append(fields,
		schema.F("output", schema.Str("Output").Doc("The signal the metrics describe: a node (out), a difference V(a,b) or a current I(R1). Default: the node called out or vout, or else the last node that no voltage source fixes.")),
		schema.F("signals", schema.ArrayOf("Signals to plot", schema.Str("Signal")).Doc("Default: every node voltage (at most 12).").Adv()),
		schema.F("temperature", schema.Qty("Temperature", "degC").With(27.0).Range(-273, 1000).Adv()),
		schema.F("reltol", schema.Num("Relative tolerance").With(1e-4).Range(1e-9, 1e-1).Doc("ngspice RELTOL; its own default is 1e-3.").Adv()),
	)
	return schema.Obj(fields...)
}

var (
	refRe     = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,39}$`)
	nodeRe    = regexp.MustCompile(`^[a-z0-9_]{1,60}$`)
	numericRe = regexp.MustCompile(`^[0-9]+$`)
	shortRe   = regexp.MustCompile(`^\s*([+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)\s*(Meg|[TGMkmunpfµμ])\s*$`)
	siShort   = map[string]float64{"T": 1e12, "G": 1e9, "M": 1e6, "Meg": 1e6, "k": 1e3, "m": 1e-3, "u": 1e-6, "µ": 1e-6, "μ": 1e-6, "n": 1e-9, "p": 1e-12, "f": 1e-15}
)

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func normNode(v string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(v))
	if n == "gnd" || n == "ground" {
		return "0", nil
	}
	if !nodeRe.MatchString(n) {
		return "", fmt.Errorf("node name %q: use letters, digits and _ (0 or gnd is ground)", v)
	}
	if numericRe.MatchString(n) {
		if n = strings.TrimLeft(n, "0"); n == "" {
			n = "0"
		}
	}
	return n, nil
}

// quantity reads a number, "4.7 uF" or the short form "4.7u".
func quantity(v any, unit string) (float64, error) {
	if s, ok := v.(string); ok {
		if m := shortRe.FindStringSubmatch(s); m != nil {
			f, err := strconv.ParseFloat(m[1], 64)
			if err != nil {
				return 0, err
			}
			return f * siShort[m[2]], nil
		}
		if unit == "V/V" {
			unit = ""
		}
	}
	if unit == "V/V" {
		unit = ""
	}
	f, err := units.Convert(v, unit)
	if err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
		err = errors.New("value must be finite")
	}
	return f, err
}

// load builds the circuit an operation was asked to analyse.
func load(env *op.Env) (*Circuit, error) {
	list, _ := env.Params["components"].([]any)
	path, err := env.Input("netlist")
	if err != nil {
		return nil, err
	}
	var c *Circuit
	var user []Model
	switch {
	case path != "" && len(list) > 0:
		return nil, errors.New("give either components or a netlist, not both")
	case path != "":
		data, err := env.Read(env.Str("netlist"), 4<<20)
		if err != nil {
			return nil, err
		}
		if c, user, err = parseNetlist(string(data)); err != nil {
			return nil, err
		}
	case len(list) > 0:
		c = &Circuit{}
		for i, raw := range list {
			m, _ := raw.(map[string]any)
			p, err := readComponent(m)
			if err != nil {
				return nil, fmt.Errorf("component %d: %w", i+1, err)
			}
			c.Components = append(c.Components, p)
		}
	default:
		return nil, errors.New("the circuit is empty: add components or choose a netlist")
	}
	var extra []struct {
		Name, Type string
		Params     map[string]any
	}
	if err := env.Decode("models", &extra); err != nil {
		return nil, fmt.Errorf("models: %w", err)
	}
	for _, e := range extra {
		m := Model{Name: e.Name, Type: e.Type, Params: map[string]float64{}}
		for k, v := range e.Params {
			f, err := quantity(v, "")
			if err != nil {
				return nil, fmt.Errorf("model %s: %s: %w", e.Name, k, err)
			}
			m.Params[k] = f
		}
		user = append(user, m)
	}
	if over, ok := env.Params["values"].(map[string]any); ok {
		for ref, v := range over {
			i := slices.IndexFunc(c.Components, func(p Component) bool { return strings.EqualFold(p.Ref, ref) })
			if i < 0 {
				return nil, fmt.Errorf("values: there is no component %s", ref)
			}
			p := &c.Components[i]
			unit, ok := valueUnit[p.Kind]
			if !ok {
				return nil, fmt.Errorf("values: %s has a model, not a value", p.Ref)
			}
			if p.Value, err = quantity(v, unit); err != nil {
				return nil, fmt.Errorf("values: %s: %w", p.Ref, err)
			}
			p.hasValue = true
		}
	}
	c.Temperature = env.Float("temperature")
	if err := c.finish(user); err != nil {
		return nil, err
	}
	return c, nil
}

func readComponent(m map[string]any) (Component, error) {
	str := func(k string) string { s, _ := m[k].(string); return s }
	f := func(k string) float64 { v, _ := m[k].(float64); return v }
	p := Component{Ref: str("ref"), Kind: strings.ToUpper(str("kind")), Model: str("model"), Waveform: str("waveform"),
		AC: f("ac"), ACPhase: f("ac_phase"), Frequency: f("frequency"), Turn: f("phase"), Damping: f("damping"), Delay: f("delay"),
		Rise: f("rise"), Fall: f("fall"), Width: f("width"), Period: f("period"), W: f("w"), L: f("l")}
	want := kindTerminals[p.Kind]
	if want == 0 {
		return p, fmt.Errorf("%s: unknown kind %q", p.Ref, p.Kind)
	}
	for i, k := range []string{"n1", "n2", "n3", "n4"} {
		s := str(k)
		if i >= want {
			if s != "" {
				return p, fmt.Errorf("%s: a %s has %d terminals, so %s must be empty", p.Ref, p.Kind, want, k)
			}
			continue
		}
		if s == "" {
			if p.Kind == "M" && k == "n4" {
				s = str("n3")
			} else {
				return p, fmt.Errorf("%s: %s is missing", p.Ref, k)
			}
		}
		p.N = append(p.N, s)
	}
	level := map[string]string{"V": "V", "I": "A"}[p.Kind]
	for k, dst := range map[string]*float64{"low": &p.Low, "high": &p.High, "offset": &p.Offset, "amplitude": &p.Amplitude} {
		if v, ok := m[k]; ok && v != nil && v != "" {
			if level == "" {
				return p, fmt.Errorf("%s: %s only applies to V and I", p.Ref, k)
			}
			x, err := quantity(v, level)
			if err != nil {
				return p, fmt.Errorf("%s: %s: %w", p.Ref, k, err)
			}
			*dst = x
		}
	}
	if v, ok := m["initial"]; ok && v != nil && v != "" {
		unit := map[string]string{"C": "V", "L": "A"}[p.Kind]
		if unit == "" {
			return p, fmt.Errorf("%s: an initial condition only applies to C and L", p.Ref)
		}
		x, err := quantity(v, unit)
		if err != nil {
			return p, fmt.Errorf("%s: initial: %w", p.Ref, err)
		}
		p.Initial, p.HasInitial = x, true
	}
	if v, ok := m["value"]; ok && v != nil && v != "" {
		unit, ok := valueUnit[p.Kind]
		if !ok {
			return p, fmt.Errorf("%s: a %s is described by its model, not by a value", p.Ref, p.Kind)
		}
		x, err := quantity(v, unit)
		if err != nil {
			return p, fmt.Errorf("%s: value: %w", p.Ref, err)
		}
		p.Value, p.hasValue = x, true
	}
	return p, nil
}

// finish checks the whole circuit and picks its models.
func (c *Circuit) finish(user []Model) error {
	if len(c.Components) < 2 || len(c.Components) > maxComponents {
		return fmt.Errorf("a circuit needs 2 to %d components", maxComponents)
	}
	library := map[string]Model{}
	for _, m := range builtin {
		library[m.Name] = m
	}
	for _, m := range user {
		if err := m.check(); err != nil {
			return err
		}
		library[m.Name] = m
	}
	used := map[string]bool{}
	refs := map[string]bool{}
	sources := 0
	for i := range c.Components {
		p := &c.Components[i]
		p.Ref = strings.ToUpper(strings.TrimSpace(p.Ref))
		if !refRe.MatchString(p.Ref) {
			return fmt.Errorf("reference %q: use a letter, then letters, digits or _", p.Ref)
		}
		if p.Kind != "OPAMP" && !strings.HasPrefix(p.Ref, p.Kind) {
			return fmt.Errorf("%s: a reference of kind %s must start with %s", p.Ref, p.Kind, p.Kind)
		}
		if refs[p.Ref] {
			return fmt.Errorf("duplicate reference %s", p.Ref)
		}
		refs[p.Ref] = true
		if len(p.N) != kindTerminals[p.Kind] {
			return fmt.Errorf("%s: needs %d nodes", p.Ref, kindTerminals[p.Kind])
		}
		same := true
		for j := range p.N {
			n, err := normNode(p.N[j])
			if err != nil {
				return fmt.Errorf("%s: %w", p.Ref, err)
			}
			p.N[j] = n
			same = same && n == p.N[0]
		}
		if same {
			return fmt.Errorf("%s: all its terminals are on node %s", p.Ref, p.N[0])
		}
		switch p.Kind {
		case "R", "L", "C":
			if !p.hasValue || !(p.Value > 0) {
				return fmt.Errorf("%s: the value must be greater than zero", p.Ref)
			}
		case "OPAMP":
			if !p.hasValue {
				p.Value = 1e6
			}
			if !(p.Value > 0) {
				return fmt.Errorf("%s: the open-loop gain must be greater than zero", p.Ref)
			}
		case "V", "I":
			sources++
			if err := p.checkSource(); err != nil {
				return fmt.Errorf("%s: %w", p.Ref, err)
			}
		default:
			if p.Model == "" {
				p.Model = map[string]string{"D": "diode", "Q": "npn", "M": "nmos"}[p.Kind]
			}
			p.Model = strings.ToLower(strings.TrimSpace(p.Model))
			m, ok := library[p.Model]
			if !ok {
				return fmt.Errorf("%s: there is no model %q (built in: %s)", p.Ref, p.Model, builtinNames())
			}
			fits := map[string][]string{"D": {"D"}, "Q": {"NPN", "PNP"}, "M": {"NMOS", "PMOS"}}[p.Kind]
			if !slices.Contains(fits, m.Type) {
				return fmt.Errorf("%s: model %s is a %s", p.Ref, m.Name, m.Type)
			}
			if !used[m.Name] {
				used[m.Name] = true
				c.Models = append(c.Models, m)
			}
			if p.Kind == "M" {
				if p.W == 0 {
					p.W = 10e-6
				}
				if p.L == 0 {
					p.L = 1e-6
				}
			}
		}
	}
	if sources == 0 {
		return errors.New("the circuit needs at least one voltage or current source")
	}
	return c.checkWiring()
}

func (p *Component) checkSource() error {
	for name, v := range map[string]float64{"value": p.Value, "ac": p.AC, "low": p.Low, "high": p.High, "offset": p.Offset, "amplitude": p.Amplitude} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%s must be finite", name)
		}
	}
	if p.AC < 0 {
		return errors.New("the AC magnitude cannot be negative; use the phase")
	}
	switch p.Waveform {
	case "":
		p.Waveform = "dc"
	case "dc", "step":
	case "pulse":
		if p.High == p.Low {
			return errors.New("a pulse needs different low and high levels")
		}
		if p.Width <= 0 {
			return errors.New("a pulse needs a width")
		}
		if p.Rise == 0 {
			p.Rise = p.Width / 1000
		}
		if p.Fall == 0 {
			p.Fall = p.Width / 1000
		}
		if p.Period != 0 && p.Period < p.Width+p.Rise+p.Fall {
			return errors.New("the pulse period is shorter than rise + width + fall")
		}
		if !p.hasValue {
			p.Value = p.Low
		}
	case "sine":
		if p.Amplitude == 0 || p.Frequency <= 0 {
			return errors.New("a sine needs an amplitude and a frequency")
		}
		if !p.hasValue {
			p.Value = p.Offset
		}
	default:
		return fmt.Errorf("unknown waveform %q", p.Waveform)
	}
	return nil
}

type groups map[string]string

func (g groups) find(n string) string {
	if _, ok := g[n]; !ok {
		g[n] = n
	}
	for g[n] != n {
		g[n] = g[g[n]]
		n = g[n]
	}
	return n
}

func (g groups) join(a, b string) bool {
	a, b = g.find(a), g.find(b)
	g[a] = b
	return a != b
}

// checkWiring finds the mistakes that make a circuit unsolvable.
func (c *Circuit) checkWiring() error {
	all, fixed := groups{}, groups{}
	count := map[string]int{}
	for _, p := range c.Components {
		for _, n := range p.N {
			count[n]++
			if !(p.Kind == "OPAMP") {
				all.join(p.N[0], n)
			}
		}
		if p.Kind == "OPAMP" {
			all.join(p.N[2], "0")
			all.join(p.N[0], p.N[1])
		}
		a, b := p.N[0], p.N[1]
		if p.Kind == "OPAMP" {
			a, b = p.N[2], "0"
		}
		if (p.Kind == "V" || p.Kind == "OPAMP") && !fixed.join(a, b) {
			return fmt.Errorf("%s closes a loop made only of voltage sources, so its current is undefined; add a series resistance", p.Ref)
		}
	}
	if count["0"] == 0 && !slices.ContainsFunc(c.Components, func(p Component) bool { return p.Kind == "OPAMP" }) {
		return errors.New("the circuit has no ground (node 0 or gnd)")
	}
	for _, n := range c.Nodes() {
		if all.find(n) != all.find("0") {
			return fmt.Errorf("node %s is not connected to ground", n)
		}
		if count[n] == 1 {
			c.Warnings = append(c.Warnings, "node "+n+" has only one connection")
		}
	}
	return nil
}

// checkDC refuses circuits whose DC solution is undefined, which ngspice
// would otherwise answer with an arbitrary number or a singular matrix.
func (c *Circuit) checkDC() error {
	dc, shorts := groups{}, groups{}
	for _, p := range c.Components {
		switch p.Kind {
		case "R", "D":
			dc.join(p.N[0], p.N[1])
		case "L", "V":
			dc.join(p.N[0], p.N[1])
			if !shorts.join(p.N[0], p.N[1]) {
				return fmt.Errorf("%s closes a loop of inductors and voltage sources, so its DC current is undefined; add a small series resistance", p.Ref)
			}
		case "OPAMP":
			dc.join(p.N[2], "0")
			shorts.join(p.N[2], "0")
		case "Q":
			dc.join(p.N[0], p.N[1])
			dc.join(p.N[1], p.N[2])
		case "M":
			dc.join(p.N[0], p.N[2])
			dc.join(p.N[2], p.N[3])
		}
	}
	for _, n := range c.Nodes() {
		if dc.find(n) != dc.find("0") {
			return fmt.Errorf("node %s has no DC path to ground (only capacitors, current sources or gates reach it), so its DC voltage is undefined; add a large resistor to ground", n)
		}
	}
	return nil
}

// Nodes lists non-ground nodes in order of first use.
func (c *Circuit) Nodes() []string {
	var out []string
	seen := map[string]bool{"0": true}
	for _, p := range c.Components {
		for _, n := range p.N {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

func (c *Circuit) part(ref string) *Component {
	for i := range c.Components {
		if strings.EqualFold(c.Components[i].Ref, ref) {
			return &c.Components[i]
		}
	}
	return nil
}

// spiceName is the element name in the generated netlist.
func (p *Component) spiceName() string {
	if p.Kind == "OPAMP" {
		return "E" + p.Ref
	}
	return p.Ref
}

// netlist writes the deck: elements, models and one analysis card. There is
// no control block; every token is a checked name or a number.
func (c *Circuit) netlist(analysis string, tran bool, stop float64, reltol float64, saves []string) string {
	var b strings.Builder
	b.WriteString("* Circuit generated by Crimson\n")
	for i := range c.Components {
		p := &c.Components[i]
		b.WriteString(p.spiceName())
		nodes := p.N
		if p.Kind == "OPAMP" {
			nodes = []string{p.N[2], "0", p.N[0], p.N[1]}
		}
		b.WriteString(" " + strings.Join(nodes, " "))
		switch p.Kind {
		case "V", "I":
			b.WriteString(" " + p.source(tran, stop))
		case "D", "Q":
			b.WriteString(" " + p.Model)
		case "M":
			b.WriteString(" " + p.Model + " w=" + num(p.W) + " l=" + num(p.L))
		default:
			b.WriteString(" " + num(p.Value))
			if p.HasInitial {
				b.WriteString(" ic=" + num(p.Initial))
			}
		}
		b.WriteByte('\n')
	}
	models := slices.Clone(c.Models)
	sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	for _, m := range models {
		b.WriteString(m.card() + "\n")
	}
	fmt.Fprintf(&b, ".options temp=%s reltol=%s\n", num(c.Temperature), num(reltol))
	b.WriteString(".save all")
	for _, s := range saves {
		b.WriteString(" " + s)
	}
	b.WriteString("\n" + analysis + "\n.end\n")
	return b.String()
}

func (p *Component) source(tran bool, stop float64) string {
	s := "DC " + num(p.Value)
	if p.AC > 0 {
		s += " AC " + num(p.AC) + " " + num(p.ACPhase)
	}
	if !tran {
		return s
	}
	switch p.Waveform {
	case "step":
		rise := p.Rise
		if rise == 0 {
			rise = min(1e-9, stop/1e6)
		}
		s += " PWL(0 0"
		if p.Delay > 0 {
			s += " " + num(p.Delay) + " 0"
		}
		s += " " + num(p.Delay+rise) + " " + num(p.Value) + ")"
	case "pulse":
		period := p.Period
		if period == 0 {
			period = 2 * (stop + p.Delay + p.Rise + p.Width + p.Fall) // once
		}
		s += fmt.Sprintf(" PULSE(%s %s %s %s %s %s %s)", num(p.Low), num(p.High), num(p.Delay), num(p.Rise), num(p.Fall), num(p.Width), num(period))
	case "sine":
		s += fmt.Sprintf(" SIN(%s %s %s %s %s %s)", num(p.Offset), num(p.Amplitude), num(p.Frequency), num(p.Delay), num(p.Damping), num(p.Turn))
	}
	return s
}

// describe lists the parts for the result page.
func (c *Circuit) table() op.View {
	rows := make([][]any, 0, len(c.Components))
	for _, p := range c.Components {
		val := p.Model
		if u, ok := valueUnit[p.Kind]; ok {
			val = units.Format(p.Value, u)
			if p.Kind == "OPAMP" {
				val = "gain " + num(p.Value)
			}
		}
		if p.Waveform != "" && p.Waveform != "dc" {
			val += " " + p.Waveform
		}
		rows = append(rows, []any{p.Ref, p.Kind, strings.Join(p.N, " "), val})
	}
	return op.TableView("Components", []op.Column{{Name: "Ref"}, {Name: "Kind"}, {Name: "Nodes"}, {Name: "Value or model"}}, rows)
}
