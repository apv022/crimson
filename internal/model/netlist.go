package model

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// This reader looks at what a SPICE netlist says and, above all, at what it
// does not say. Unlike the reader of the circuit operations it keeps going
// past parts it cannot evaluate, so that they can be reported.

const (
	maxParts = 20_000
	maxPins  = 500 // of one subcircuit
)

type part struct {
	ref, kind string // kind is the SPICE letter
	nodes     []string
	value     *float64
	problem   string // why value is nil, for parts that need one
	model     string
	line      int
}

type netlist struct {
	title    string
	parts    []part
	models   map[string]bool
	subckts  map[string]bool
	includes []int // lines that pull in other files
	params   bool
	control  bool
	inner    bool // has subcircuit definitions
}

func (n *netlist) part(ref string) *part {
	for i := range n.parts {
		if strings.EqualFold(n.parts[i].ref, ref) {
			return &n.parts[i]
		}
	}
	return nil
}

func (n *netlist) refs(kind string) []string {
	var out []string
	for _, p := range n.parts {
		if p.kind == kind {
			out = append(out, p.ref)
		}
	}
	return out
}

var spiceNum = regexp.MustCompile(`(?i)^([+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)(meg|mil|[tgkmunpfµ])?[a-zΩµ]*$`)

var spiceScale = map[string]float64{"": 1, "t": 1e12, "g": 1e9, "meg": 1e6, "k": 1e3, "mil": 25.4e-6, "m": 1e-3, "u": 1e-6, "µ": 1e-6, "n": 1e-9, "p": 1e-12, "f": 1e-15}

// spiceValue parses 10k, 4.7u or 2meg. In SPICE M is milli.
func spiceValue(s string) (float64, error) {
	m := spiceNum.FindStringSubmatch(s)
	if m == nil {
		if strings.ContainsAny(s, "{}'") {
			return 0, fmt.Errorf("%s is a parameter expression, which is not evaluated", clip(s, 40))
		}
		return 0, fmt.Errorf("%q is not a number", clip(s, 40))
	}
	v, err := strconv.ParseFloat(m[1], 64)
	v *= spiceScale[strings.ToLower(m[2])]
	if err != nil || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%q is out of range", clip(s, 40))
	}
	return v, nil
}

// nodeCount is the number of nodes that decide what floats.
var nodeCount = map[string]int{"R": 2, "L": 2, "C": 2, "V": 2, "I": 2, "D": 2, "B": 2, "E": 4, "G": 4, "F": 2, "H": 2, "Q": 3, "J": 3, "M": 4, "S": 4, "T": 4}

func readNetlist(text string) (*netlist, error) {
	if len(text) > 4<<20 {
		return nil, errors.New("the netlist is larger than 4 MB")
	}
	if strings.IndexByte(text, 0) >= 0 {
		return nil, errors.New("this is a binary file, not a netlist")
	}
	n := &netlist{models: map[string]bool{}, subckts: map[string]bool{}}
	type card struct {
		line int
		text string
		more []string // continuation lines
	}
	var cards []card
	for i, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(raw)
		if i == 0 { // SPICE: the first line is the title
			n.title = s
			continue
		}
		if s == "" || strings.ContainsRune("*;$", rune(s[0])) {
			continue
		}
		s, _, _ = strings.Cut(s, ";")
		s, _, _ = strings.Cut(s, " $")
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if s[0] == '+' {
			if len(cards) == 0 {
				return nil, fmt.Errorf("line %d: a continuation line has nothing to continue", i+1)
			}
			last := &cards[len(cards)-1]
			last.more = append(last.more, s[1:])
			continue
		}
		cards = append(cards, card{line: i + 1, text: s})
	}
	depth, control := 0, false
	seen := map[string]bool{}
	for _, k := range cards {
		if len(k.more) > 0 {
			k.text += " " + strings.Join(k.more, " ")
		}
		f := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ", ",", " ", "\t", " ").Replace(k.text))
		if strings.ContainsAny(k.text, "{'") { // keep expressions whole
			f = splitKeeping(k.text)
		}
		if len(f) == 0 {
			continue
		}
		word := strings.ToLower(f[0])
		if control {
			control = word != ".endc"
			continue
		}
		switch word {
		case ".control":
			control, n.control = true, true
			continue
		case ".subckt":
			depth++
			n.inner = true
			if len(f) > 1 {
				n.subckts[strings.ToLower(f[1])] = true
			}
			continue
		case ".ends":
			depth = max(0, depth-1)
			continue
		case ".model":
			if len(f) > 1 {
				n.models[strings.ToLower(f[1])] = true
			}
			continue
		case ".include", ".inc", ".lib":
			n.includes = append(n.includes, k.line)
			continue
		case ".param", ".params", ".func":
			n.params = true
			continue
		case ".end":
		}
		if word == ".end" {
			break
		}
		if word[0] == '.' || depth > 0 {
			continue
		}
		if len(n.parts) >= maxParts {
			return nil, fmt.Errorf("more than %d parts", maxParts)
		}
		p := part{ref: clip(strings.ToUpper(f[0]), 60), kind: strings.ToUpper(f[0][:1]), line: k.line}
		if seen[p.ref] {
			return nil, fmt.Errorf("line %d: %s appears twice", k.line, p.ref)
		}
		seen[p.ref] = true
		if p.kind == "X" {
			// Nodes, then the subcircuit's name, then parameters.
			rest := f[1:]
			if at := slices.IndexFunc(rest, func(s string) bool { return strings.Contains(s, "=") || strings.EqualFold(s, "params:") }); at >= 0 {
				rest = rest[:at]
				if at+1 < len(f) && f[at+1] == "=" && len(rest) > 0 {
					rest = rest[:len(rest)-1]
				}
			}
			if len(rest) < 2 {
				return nil, fmt.Errorf("line %d: %s needs nodes and a subcircuit name", k.line, p.ref)
			}
			if len(rest) > maxPins {
				return nil, fmt.Errorf("line %d: %s has more than %d nodes", k.line, p.ref, maxPins)
			}
			p.nodes, p.model = nodesOf(rest[:len(rest)-1]), strings.ToLower(rest[len(rest)-1])
			n.parts = append(n.parts, p)
			continue
		}
		count := nodeCount[p.kind]
		if count == 0 {
			p.problem = "the element type " + p.kind + " is not known"
			n.parts = append(n.parts, p)
			continue
		}
		if len(f) < count+1 {
			return nil, fmt.Errorf("line %d: %s needs %d nodes", k.line, p.ref, count)
		}
		p.nodes = nodesOf(f[1 : count+1])
		rest := f[count+1:]
		switch p.kind {
		case "R", "L", "C":
			if len(rest) == 0 {
				p.problem = "no value is given"
				break
			}
			v, err := spiceValue(rest[0])
			if err != nil {
				p.problem = err.Error()
				break
			}
			p.value = &v
		case "D", "Q", "J", "M", "S":
			for _, s := range rest {
				if !strings.Contains(s, "=") {
					p.model = strings.ToLower(s)
					// A bipolar transistor may name its substrate first.
					if n.models[p.model] || p.kind != "Q" {
						break
					}
				}
			}
			if p.model == "" {
				p.problem = "no model is named"
			}
		case "V", "I", "B", "E", "G", "F", "H":
			if len(rest) == 0 {
				p.problem = "no value is given"
			}
		}
		n.parts = append(n.parts, p)
	}
	return n, nil
}

func nodesOf(f []string) []string {
	out := make([]string, len(f))
	for i, s := range f {
		s = strings.ToLower(s)
		if s == "gnd" {
			s = "0"
		}
		out[i] = s
	}
	return out
}

// splitKeeping splits at spaces outside braces and quotes.
func splitKeeping(s string) []string {
	var out []string
	var b strings.Builder
	depth, quote := 0, false
	for _, r := range s {
		switch {
		case r == '{':
			depth++
		case r == '}':
			depth--
		case r == '\'':
			quote = !quote
		}
		if (r == ' ' || r == '\t' || r == ',') && depth <= 0 && !quote {
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			continue
		}
		b.WriteRune(r)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

// dcPins says how many of a part's first nodes direct current connects. The
// controlling nodes of a source or switch carry none, and neither does the
// gate of a field-effect transistor, which is counted here to keep a gate that
// a driver holds from being reported.
func dcPins(kind string, nodes int) int {
	switch kind {
	case "C", "I":
		return 0
	case "E", "G", "S":
		return 2
	}
	return nodes
}

// CircuitReport says what a schematic fixes and what it leaves open.
type CircuitReport struct {
	File    string
	Motor   string
	Parts   int
	Nodes   int
	Issues  Issues
	Fixes   []string // what the netlist determines
	Missing []string // what no schematic says
	Open    []string // what neither it nor the experiment says
	Left    []string // the part of Open that the simulation has no place for
}

// addCircuit looks at the netlist of a motor. given tells which fields of the
// motor the experiment declares.
func (r *Report) addCircuit(file, motor string, n *netlist, given func(field string) bool) {
	rep := CircuitReport{File: file, Motor: motor, Parts: len(n.parts)}
	warn := func(line int, where, fix, format string, a ...any) {
		rep.Issues.add(Issue{Severity: Warning, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: file, Line: line})
	}
	where := "circuit " + file
	uses := map[string][]string{}
	links := map[string][]string{} // direct current paths
	for _, p := range n.parts {
		for i, a := range p.nodes {
			uses[a] = append(uses[a], p.ref)
			// Nodes that direct current can pass between, as a chain.
			if k := dcPins(p.kind, len(p.nodes)); i > 0 && i < k {
				b := p.nodes[i-1]
				links[a], links[b] = append(links[a], b), append(links[b], a)
			}
		}
		if p.problem != "" {
			warn(p.line, where, "", "%s: %s, so its behaviour is not determined", p.ref, p.problem)
		}
		switch {
		case p.kind == "X" && !n.subckts[p.model]:
			warn(p.line, where, "add the .subckt definition", "%s uses the subcircuit %q, which the netlist does not define", p.ref, p.model)
		case p.kind != "X" && p.model != "" && !n.models[p.model]:
			warn(p.line, where, "add its .model line", "%s uses the model %q, which the netlist does not define", p.ref, p.model)
		}
	}
	rep.Nodes = len(uses)
	if len(n.parts) == 0 {
		warn(0, where, "", "the netlist has no parts")
	} else if uses["0"] == nil {
		warn(0, where, "connect one node to 0", "no node is ground (0), so no voltage is determined")
	}
	names := make([]string, 0, len(uses))
	for k := range uses {
		names = append(names, k)
	}
	slices.Sort(names)
	reached := map[string]bool{"0": true}
	for queue := []string{"0"}; len(queue) > 0; queue = queue[1:] {
		for _, b := range links[queue[0]] {
			if !reached[b] {
				reached[b] = true
				queue = append(queue, b)
			}
		}
	}
	for _, k := range names {
		switch {
		case len(uses[k]) == 1:
			warn(0, where, "", "the node %q is connected only to %s", clip(k, 40), uses[k][0])
		case uses["0"] != nil && !reached[k]:
			warn(0, where, "add a resistor to ground", "the node %q has no direct-current path to ground, so its voltage is not determined", clip(k, 40))
		}
	}
	for _, line := range n.includes {
		warn(line, where, "", "the netlist includes another file, which is not read")
	}
	if n.params {
		warn(0, where, "", "the netlist has parameters; expressions are not evaluated")
	}
	if n.control {
		rep.Issues.add(Issue{Severity: Note, Where: where, Message: "the control block holds commands and is never run", File: file})
	}
	if !slices.ContainsFunc(n.parts, func(p part) bool { return p.kind == "V" || p.kind == "I" || p.kind == "B" }) {
		warn(0, where, "", "the netlist has no source; the supply voltage comes from the experiment")
	}
	rep.Fixes = []string{"how its parts are connected", "the values written on its parts"}
	for _, x := range []struct{ what, field string }{
		{"the torque constant and back-EMF constant", "torque_constant"},
		{"the gear ratio", "gear"},
		{"the rotor inertia", "rotor_inertia"},
		{"the friction of bearings and gears", "viscous_friction"},
		{"how the windings heat and cool (thermal resistance and capacitance)", "thermal"},
		{"tolerances, and how values change with temperature or saturation", ""},
		{"delays and resistance of a driver that is drawn as an ideal part", ""},
	} {
		rep.Missing = append(rep.Missing, x.what)
		if x.field == "" || !given(x.field) && !(x.field == "viscous_friction" && given("coulomb_friction")) {
			rep.Open = append(rep.Open, x.what+" of motor "+motor)
			if x.field == "" {
				rep.Left = append(rep.Left, x.what+" of motor "+motor)
			}
		}
	}
	rep.Missing = append(rep.Missing, "the mechanical load and how the motor is mounted")
	r.Circuits = append(r.Circuits, rep)
}
