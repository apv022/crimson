package electronics

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// LineError is a problem at a line of an imported file.
type LineError struct {
	Line int
	Msg  string
}

func (e *LineError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

var spiceNumRe = regexp.MustCompile(`(?i)^([+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)(meg|mil|[tgkmunpfµ])?[a-zΩµ]*$`)
var spiceSuffix = map[string]float64{"t": 1e12, "g": 1e9, "meg": 1e6, "k": 1e3, "mil": 25.4e-6, "m": 1e-3, "u": 1e-6, "µ": 1e-6, "n": 1e-9, "p": 1e-12, "f": 1e-15, "": 1}

// spiceNumber parses SPICE scalars like 10k, 4.7u, 2meg (M is milli here).
func spiceNumber(s string) (float64, error) {
	m := spiceNumRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	v *= spiceSuffix[strings.ToLower(m[2])]
	if err != nil || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%q is out of range", s)
	}
	return v, nil
}

type card struct {
	line int
	text string
}

// cards joins continuation lines and strips comments. SPICE always treats
// the first line as a title.
func cards(text string) (title string, out []card, err error) {
	if strings.IndexByte(text, 0) >= 0 {
		return "", nil, errors.New("this is a binary file, not a netlist")
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 100_000 {
		return "", nil, errors.New("the netlist has more than 100,000 lines")
	}
	title = strings.TrimSpace(lines[0])
	for i, raw := range lines[1:] {
		no := i + 2
		s := strings.TrimSpace(raw)
		if strings.HasPrefix(strings.ToLower(s), "*#") {
			return "", nil, &LineError{no, "*# lines are ngspice commands; use circuit.deck to run a full deck"}
		}
		if s == "" || s[0] == '*' || s[0] == ';' || s[0] == '$' {
			continue
		}
		if j := strings.IndexByte(s, ';'); j >= 0 {
			s = s[:j]
		}
		if j := strings.Index(s, " $"); j >= 0 {
			s = s[:j]
		}
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if s[0] == '+' {
			if len(out) == 0 {
				return "", nil, &LineError{no, "a continuation line has nothing to continue"}
			}
			out[len(out)-1].text += " " + s[1:]
			continue
		}
		out = append(out, card{no, s})
	}
	return title, out, nil
}

// fields splits a card at spaces, commas, parentheses and "=". Parentheses
// and "=" stay as their own tokens.
func fields(s string) []string {
	s = strings.NewReplacer("(", " ( ", ")", " ) ", "=", " = ", ",", " ", "\t", " ").Replace(s)
	return strings.Fields(s)
}

func bare(f []string) []string {
	return slices.DeleteFunc(slices.Clone(f), func(s string) bool { return s == "(" || s == ")" })
}

// parseNetlist reads the supported subset: R L C V I D Q M elements, E as an
// ideal op-amp, .model, and the analysis cards as suggestions. A control
// block is accepted only when it holds nothing but the plain run and output
// commands that older Crimson versions wrote.
func parseNetlist(text string) (*Circuit, []Model, error) {
	title, list, err := cards(text)
	if err != nil {
		return nil, nil, err
	}
	c := &Circuit{}
	if f := strings.Fields(title); len(f) >= 4 && !strings.HasPrefix(title, "*") && strings.ContainsRune("RLCVIDQM", rune(strings.ToUpper(f[0])[0])) {
		if _, err := spiceNumber(f[len(f)-1]); err == nil {
			c.Warnings = append(c.Warnings, "line 1 is the title in SPICE and was not read as a component: "+clip(title, 80))
		}
	}
	names := nodeNames{to: map[string]string{}, taken: map[string]bool{}}
	var models []Model
	control := false
	for _, k := range list {
		fail := func(format string, a ...any) error { return &LineError{k.line, fmt.Sprintf(format, a...)} }
		f := fields(k.text)
		if len(f) == 0 {
			continue
		}
		word := strings.ToLower(f[0])
		if control {
			switch word {
			case ".endc":
				control = false
			case "set", "run", "quit", "wrdata", "print", "plot":
			case "op", "tran", "ac", "dc":
				if err := c.hint("."+word, bare(f[1:])); err != nil {
					return nil, nil, fail("%v", err)
				}
			default:
				return nil, nil, fail("control command %q is not supported here; use circuit.deck to run a full deck", clip(word, 40))
			}
			continue
		}
		if word[0] == '.' {
			switch word {
			case ".control":
				control = true
			case ".end":
				goto done
			case ".op", ".tran", ".ac", ".dc":
				if err := c.hint(word, bare(f[1:])); err != nil {
					return nil, nil, fail("%v", err)
				}
			case ".model":
				m, err := parseModel(f[1:])
				if err != nil {
					return nil, nil, fail("%v", err)
				}
				models = append(models, m)
			case ".print", ".plot", ".probe", ".save", ".title", ".backanno":
			case ".options", ".option", ".opt", ".temp":
				c.Warnings = append(c.Warnings, fmt.Sprintf("line %d: %s is ignored; set the temperature and tolerance in the study", k.line, word))
			default:
				return nil, nil, fail("%s is not supported here; use circuit.deck to run a full deck", clip(word, 40))
			}
			continue
		}
		p, err := parseElement(f, &names)
		if err != nil {
			return nil, nil, fail("%v", err)
		}
		if len(c.Components) >= maxComponents {
			return nil, nil, fail("more than %d components", maxComponents)
		}
		c.Components = append(c.Components, p)
	}
done:
	if len(c.Components) == 0 {
		return nil, nil, errors.New("the netlist has no components")
	}
	for i := range c.Components {
		if p := &c.Components[i]; p.Kind != "OPAMP" && p.Model != "" {
			p.Model = strings.ToLower(p.Model)
		}
	}
	c.Warnings = append(c.Warnings, names.notes...)
	return c, models, nil
}

// nodeNames maps the names a file uses to names every tool accepts.
type nodeNames struct {
	to    map[string]string
	taken map[string]bool
	notes []string
}

var notNode = regexp.MustCompile(`[^a-z0-9_]`)

func (t *nodeNames) get(s string) (string, error) {
	low := strings.ToLower(s)
	if n, ok := t.to[low]; ok {
		return n, nil
	}
	if s == "(" || s == ")" || s == "=" || len(s) > 60 {
		return "", fmt.Errorf("unexpected %q where a node name belongs", clip(s, 40))
	}
	n, err := normNode(low)
	if err != nil {
		n = notNode.ReplaceAllString(strings.ReplaceAll(low, "+", "p"), "_")
		if n == "gnd" || strings.Trim(n, "0") == "" {
			n = "n_" + n
		}
	}
	base := n
	for i := 2; n != "0" && t.taken[n]; i++ {
		n = base + "_" + strconv.Itoa(i)
	}
	if n != low && err != nil {
		t.notes = append(t.notes, fmt.Sprintf("node %q is called %s here", s, n))
	}
	t.to[low], t.taken[n] = n, true
	return n, nil
}

func parseElement(f []string, names *nodeNames) (Component, error) {
	ref := strings.ToUpper(f[0])
	kind := ref[:1]
	p := Component{Ref: ref, Kind: kind}
	n := map[string]int{"R": 2, "L": 2, "C": 2, "V": 2, "I": 2, "D": 2, "Q": 3, "M": 4, "E": 4}[kind]
	if n == 0 {
		return p, fmt.Errorf("%s: element type %s is not supported here (R L C V I D Q M, and E as an op-amp); use circuit.deck to run a full deck", clip(ref, 40), clip(kind, 4))
	}
	if len(f) < n+1 {
		return p, fmt.Errorf("%s needs %d nodes", clip(ref, 40), n)
	}
	for _, s := range f[1 : n+1] {
		node, err := names.get(s)
		if err != nil {
			return p, fmt.Errorf("%s: %w", ref, err)
		}
		p.N = append(p.N, node)
	}
	rest := f[n+1:]
	switch kind {
	case "R", "L", "C":
		if len(rest) == 0 {
			return p, fmt.Errorf("%s has no value", ref)
		}
		v, err := spiceNumber(rest[0])
		if err != nil {
			return p, fmt.Errorf("%s: %w (expressions and models are not supported)", ref, err)
		}
		p.Value, p.hasValue = v, true
		opts, err := assignments(rest[1:])
		if err != nil {
			return p, fmt.Errorf("%s: %w", ref, err)
		}
		for k, v := range opts {
			if k != "ic" || kind == "R" {
				return p, fmt.Errorf("%s: option %q is not supported", ref, clip(k, 40))
			}
			p.Initial, p.HasInitial = v, true
		}
	case "V", "I":
		if err := parseSource(&p, rest); err != nil {
			return p, fmt.Errorf("%s: %w", ref, err)
		}
	case "D", "Q":
		if len(rest) != 1 {
			return p, fmt.Errorf("%s: expected one model name after the nodes (area factors, substrate nodes and options are not supported)", ref)
		}
		p.Model = rest[0]
	case "M":
		if len(rest) == 0 || (len(rest) > 1 && rest[1] == "=") {
			return p, fmt.Errorf("%s: expected drain, gate, source and bulk nodes, then a model name", ref)
		}
		p.Model = rest[0]
		opts, err := assignments(rest[1:])
		if err != nil {
			return p, fmt.Errorf("%s: %w", ref, err)
		}
		for k, v := range opts {
			switch k {
			case "w":
				p.W = v
			case "l":
				p.L = v
			default:
				return p, fmt.Errorf("%s: option %q is not supported", ref, clip(k, 40))
			}
			if v <= 0 {
				return p, fmt.Errorf("%s: %s must be greater than zero", ref, k)
			}
		}
	case "E":
		if len(rest) != 1 {
			return p, fmt.Errorf("%s: only a plain gain is supported", ref)
		}
		v, err := spiceNumber(rest[0])
		if err != nil {
			return p, fmt.Errorf("%s: %w", ref, err)
		}
		if p.N[1] != "0" {
			return p, fmt.Errorf("%s: a controlled source is read as an op-amp, so its second node must be ground", ref)
		}
		p.Kind, p.N, p.Value, p.hasValue = "OPAMP", []string{p.N[2], p.N[3], p.N[0]}, v, true
	}
	return p, nil
}

func assignments(f []string) (map[string]float64, error) {
	out := map[string]float64{}
	f = bare(f)
	for i := 0; i < len(f); i += 3 {
		if i+2 >= len(f) || f[i+1] != "=" {
			return nil, fmt.Errorf("expected name=value at %q", clip(f[i], 40))
		}
		v, err := spiceNumber(f[i+2])
		if err != nil {
			return nil, err
		}
		out[strings.ToLower(f[i])] = v
	}
	return out, nil
}

func parseSource(p *Component, f []string) error {
	f = bare(f)
	numbers := func(from int) ([]float64, int) {
		var v []float64
		for ; from < len(f); from++ {
			x, err := spiceNumber(f[from])
			if err != nil {
				break
			}
			v = append(v, x)
		}
		return v, from
	}
	p.Waveform = "dc"
	for i := 0; i < len(f); {
		word := strings.ToLower(f[i])
		if _, err := spiceNumber(word); err == nil && i == 0 {
			word = "dc"
			i--
		}
		v, next := numbers(i + 1)
		at := func(k int) float64 {
			if k < len(v) {
				return v[k]
			}
			return 0
		}
		switch word {
		case "dc":
			if len(v) != 1 {
				return errors.New("DC needs one value")
			}
			p.Value, p.hasValue = v[0], true
		case "ac":
			if len(v) > 2 {
				return errors.New("AC takes a magnitude and a phase")
			}
			p.AC, p.ACPhase = 1, at(1)
			if len(v) > 0 {
				p.AC = v[0]
			}
		case "pulse":
			if len(v) < 2 || len(v) > 7 {
				return errors.New("PULSE takes 2 to 7 numbers")
			}
			p.Low, p.High, p.Delay, p.Rise, p.Fall, p.Width, p.Period = v[0], v[1], at(2), at(3), at(4), at(5), at(6)
			p.Waveform = "pulse"
			if p.Width == 0 { // SPICE: the rest of the simulation
				if p.Low != 0 {
					return errors.New("PULSE without a width is only supported when it starts from 0")
				}
				p.Waveform = "step"
				if !p.hasValue {
					p.Value, p.hasValue = p.High, true
				} else if p.Value != p.High {
					return errors.New("PULSE without a width needs a DC value equal to the pulse level, or none")
				}
			}
		case "sin", "sine":
			if len(v) < 3 || len(v) > 6 {
				return errors.New("SIN takes 3 to 6 numbers")
			}
			p.Waveform, p.Offset, p.Amplitude, p.Frequency, p.Delay, p.Damping, p.Turn = "sine", v[0], v[1], v[2], at(3), at(4), at(5)
		default:
			return fmt.Errorf("source option %q is not supported (DC, AC, PULSE, SIN)", clip(f[i], 40))
		}
		i = next
	}
	for _, t := range []float64{p.Delay, p.Rise, p.Fall, p.Width, p.Period} {
		if t < 0 {
			return errors.New("times cannot be negative")
		}
	}
	return nil
}

func parseModel(f []string) (Model, error) {
	if len(f) < 2 {
		return Model{}, errors.New(".model needs a name and a type")
	}
	opts, err := assignments(f[2:])
	if err != nil {
		return Model{}, fmt.Errorf(".model %s: %w", clip(f[0], 40), err)
	}
	m := Model{Name: f[0], Type: f[1], Params: opts}
	return m, m.check()
}

func (c *Circuit) hint(kind string, f []string) error {
	nums := func(f []string) ([]float64, error) {
		var out []float64
		for _, s := range f {
			if strings.EqualFold(s, "uic") {
				continue
			}
			v, err := spiceNumber(s)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	h := &c.Hints
	switch kind {
	case ".op":
		h.OP = true
	case ".tran":
		v, err := nums(f)
		if err != nil {
			return err
		}
		if len(v) < 2 || v[0] <= 0 || v[1] <= 0 {
			return errors.New(".tran needs a step and a stop time")
		}
		h.HasTran, h.TranStep, h.TranStop = true, v[0], v[1]
		if len(v) > 2 {
			h.TranStart = v[2]
		}
	case ".ac":
		if len(f) != 4 {
			return errors.New(".ac needs dec, oct or lin, a number of points and two frequencies")
		}
		v, err := nums(f[1:])
		if err != nil {
			return err
		}
		h.ACScale = strings.ToLower(f[0])
		if (h.ACScale != "dec" && h.ACScale != "oct" && h.ACScale != "lin") || v[1] <= 0 || v[2] <= v[1] {
			return errors.New(".ac needs dec, oct or lin and two rising frequencies")
		}
		h.HasAC, h.ACPoints, h.ACStart, h.ACStop = true, v[0], v[1], v[2]
	case ".dc":
		if len(f) != 4 {
			return errors.New(".dc needs one source, start, stop and step (nested sweeps are not supported)")
		}
		v, err := nums(f[1:])
		if err != nil {
			return err
		}
		h.HasDC, h.DCSource, h.DCFrom, h.DCTo, h.DCStep = true, strings.ToUpper(f[0]), v[0], v[1], v[2]
	}
	return nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
