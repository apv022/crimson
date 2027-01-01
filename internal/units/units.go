// Package units parses quantities such as "4.7 uF" or "9.81 m/s^2", checks
// their physical dimension and converts them to coherent SI values. Adding
// volts to amps is an error here, not a silent bug.
//
// Plane angle is kept as its own dimension so that Hz and rad/s do not mix
// without an explicit factor of 2π.
package units

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Dim is the exponent of each base dimension:
// length, mass, time, current, temperature, amount, luminous intensity, angle
// and level (decibel), which never mixes with a plain ratio.
type Dim [9]int8

const (
	dL = iota
	dM
	dT
	dI
	dTh
	dN
	dJ
	dA
	dB
)

var baseSymbols = [9]string{"m", "kg", "s", "A", "K", "mol", "cd", "rad", "dB"}

// Unit is a parsed unit expression. A value v in this unit equals
// v*Factor + Offset in coherent SI.
type Unit struct {
	Symbol string
	Dim    Dim
	Factor float64
	Offset float64
}

type def struct {
	dim      Dim
	factor   float64
	offset   float64
	prefixed bool // accepts SI prefixes
}

func dim(l, m, t, i, th, n, j, a int8) Dim { return Dim{l, m, t, i, th, n, j, a, 0} }

var (
	none     = Dim{}
	length   = dim(1, 0, 0, 0, 0, 0, 0, 0)
	mass     = dim(0, 1, 0, 0, 0, 0, 0, 0)
	duration = dim(0, 0, 1, 0, 0, 0, 0, 0)
	force    = dim(1, 1, -2, 0, 0, 0, 0, 0)
	pressure = dim(-1, 1, -2, 0, 0, 0, 0, 0)
	energy   = dim(2, 1, -2, 0, 0, 0, 0, 0)
	power    = dim(2, 1, -3, 0, 0, 0, 0, 0)
	charge   = dim(0, 0, 1, 1, 0, 0, 0, 0)
	voltage  = dim(2, 1, -3, -1, 0, 0, 0, 0)
)

var table = map[string]def{
	"1": {none, 1, 0, false}, "%": {none, 0.01, 0, false}, "ppm": {none, 1e-6, 0, false},
	"dB": {Dim{dB: 1}, 1, 0, false},

	"m": {length, 1, 0, true}, "in": {length, 0.0254, 0, false}, "ft": {length, 0.3048, 0, false},
	"yd": {length, 0.9144, 0, false}, "mi": {length, 1609.344, 0, false}, "mil": {length, 2.54e-5, 0, false},
	"g":   {mass, 1e-3, 0, true},
	"lb":  {mass, 0.45359237, 0, false},
	"t":   {mass, 1000, 0, false},
	"s":   {duration, 1, 0, true},
	"min": {duration, 60, 0, false},
	"h":   {duration, 3600, 0, false},
	"day": {duration, 86400, 0, false},

	"A":    {dim(0, 0, 0, 1, 0, 0, 0, 0), 1, 0, true},
	"K":    {dim(0, 0, 0, 0, 1, 0, 0, 0), 1, 0, true},
	"degC": {dim(0, 0, 0, 0, 1, 0, 0, 0), 1, 273.15, false},
	"degF": {dim(0, 0, 0, 0, 1, 0, 0, 0), 5.0 / 9.0, 459.67 * 5.0 / 9.0, false},
	"mol":  {dim(0, 0, 0, 0, 0, 1, 0, 0), 1, 0, true},
	"cd":   {dim(0, 0, 0, 0, 0, 0, 1, 0), 1, 0, true},

	"rad": {dim(0, 0, 0, 0, 0, 0, 0, 1), 1, 0, true},
	"deg": {dim(0, 0, 0, 0, 0, 0, 0, 1), math.Pi / 180, 0, false},
	"rev": {dim(0, 0, 0, 0, 0, 0, 0, 1), 2 * math.Pi, 0, false},
	"rpm": {dim(0, 0, -1, 0, 0, 0, 0, 1), 2 * math.Pi / 60, 0, false},

	"Hz": {dim(0, 0, -1, 0, 0, 0, 0, 0), 1, 0, true},
	"N":  {force, 1, 0, true}, "lbf": {force, 4.4482216152605, 0, false}, "kgf": {force, 9.80665, 0, false},
	"Pa": {pressure, 1, 0, true}, "bar": {pressure, 1e5, 0, true}, "atm": {pressure, 101325, 0, false},
	"psi": {pressure, 6894.757293168, 0, false},
	"J":   {energy, 1, 0, true}, "eV": {energy, 1.602176634e-19, 0, true}, "cal": {energy, 4.184, 0, true},
	"Wh": {energy, 3600, 0, true},
	"W":  {power, 1, 0, true}, "hp": {power, 745.69987158227, 0, false},
	"C": {charge, 1, 0, true}, "Ah": {charge, 3600, 0, true},
	"V":   {voltage, 1, 0, true},
	"F":   {dim(-2, -1, 4, 2, 0, 0, 0, 0), 1, 0, true},
	"ohm": {dim(2, 1, -3, -2, 0, 0, 0, 0), 1, 0, true},
	"S":   {dim(-2, -1, 3, 2, 0, 0, 0, 0), 1, 0, true},
	"Wb":  {dim(2, 1, -2, -1, 0, 0, 0, 0), 1, 0, true},
	"T":   {dim(0, 1, -2, -1, 0, 0, 0, 0), 1, 0, true},
	"H":   {dim(2, 1, -2, -2, 0, 0, 0, 0), 1, 0, true},
	"L":   {dim(3, 0, 0, 0, 0, 0, 0, 0), 1e-3, 0, true},
	"gn":  {dim(1, 0, -2, 0, 0, 0, 0, 0), 9.80665, 0, false},
	"mph": {dim(1, 0, -1, 0, 0, 0, 0, 0), 0.44704, 0, false},
}

var prefixes = []struct {
	p string
	f float64
}{
	{"da", 10}, {"Y", 1e24}, {"Z", 1e21}, {"E", 1e18}, {"P", 1e15}, {"T", 1e12}, {"G", 1e9},
	{"M", 1e6}, {"k", 1e3}, {"h", 1e2}, {"d", 1e-1}, {"c", 1e-2}, {"m", 1e-3},
	{"u", 1e-6}, {"n", 1e-9}, {"p", 1e-12}, {"f", 1e-15}, {"a", 1e-18},
}

var aliases = strings.NewReplacer("µ", "u", "μ", "u", "Ω", "ohm", "Ω", "ohm", "°C", "degC", "°F", "degF", "°", "deg", "·", "*", "⋅", "*", "²", "^2", "³", "^3", "⁴", "^4")

var words = map[string]string{
	"ohms": "ohm", "Ohm": "ohm", "Ohms": "ohm", "sec": "s", "secs": "s", "seconds": "s", "hr": "h",
	"meter": "m", "meters": "m", "metre": "m", "metres": "m", "volt": "V", "volts": "V", "amp": "A",
	"amps": "A", "watt": "W", "watts": "W", "farad": "F", "henry": "H", "hertz": "Hz", "newton": "N",
	"newtons": "N", "pascal": "Pa", "joule": "J", "radians": "rad", "degrees": "deg", "kelvin": "K",
	"percent": "%", "liter": "L", "litre": "L", "l": "L",
}

func lookup(sym string) (def, float64, bool) {
	if w, ok := words[sym]; ok {
		sym = w
	}
	if d, ok := table[sym]; ok {
		return d, 1, true
	}
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(sym, p.p); ok && rest != "" {
			if w, isWord := words[rest]; isWord {
				rest = w
			}
			if d, ok := table[rest]; ok && d.prefixed {
				return d, p.f, true
			}
		}
	}
	return def{}, 0, false
}

// ParseUnit parses a unit expression such as "N*mm", "kg/m^3" or "m/s^2".
// Everything after a "/" divides until the next "*": "J/kg*K" is (J/kg)*K,
// so write "J/(kg*K)" or "J/kg/K".
func ParseUnit(expr string) (Unit, error) {
	sym := strings.TrimSpace(expr)
	if sym == "" || sym == "-" {
		return Unit{Symbol: "", Factor: 1}, nil
	}
	s := aliases.Replace(sym)
	u := Unit{Symbol: sym, Factor: 1}
	if d, ok := table[s]; ok { // the whole expression is one symbol (handles offsets)
		u.Dim, u.Factor, u.Offset = d.dim, d.factor, d.offset
		return u, nil
	}
	p := parser{r: []rune(s)}
	if err := p.expression(&u, 1, 0); err != nil {
		return Unit{}, fmt.Errorf("unit %q: %w", expr, err)
	}
	if p.i < len(p.r) {
		return Unit{}, fmt.Errorf("unit %q: unexpected %q", expr, string(p.r[p.i]))
	}
	for _, e := range p.dim {
		if e > 127 || e < -128 {
			return Unit{}, fmt.Errorf("unit %q: bad exponent", expr)
		}
	}
	for b, e := range p.dim {
		u.Dim[b] = int8(e)
	}
	if u.Factor == 0 || math.IsInf(u.Factor, 0) {
		return Unit{}, fmt.Errorf("unit %q is out of range", expr)
	}
	return u, nil
}

// parser reads products, quotients and powers of unit symbols. Exponents are
// summed in int so that a long product cannot wrap around into another
// dimension.
type parser struct {
	r   []rune
	i   int
	dim [len(Dim{})]int
}

// expression reads terms up to the end or a closing parenthesis. scale is the
// power the whole expression is raised to.
func (p *parser) expression(u *Unit, scale, depth int) error {
	if depth > 8 {
		return errors.New("too many parentheses")
	}
	sign, terms, pending := 1, 0, false
	for p.i < len(p.r) {
		switch c := p.r[p.i]; {
		case c == ' ':
			p.i++
			continue
		case c == '*' || c == '/':
			if terms == 0 || pending {
				return fmt.Errorf("unexpected %q", string(c))
			}
			p.i++
			sign, pending = 1, true
			if c == '/' {
				sign = -1
			}
			continue
		case c == ')':
			if terms == 0 || pending {
				return errors.New(`unexpected ")"`)
			}
			return nil
		case c == '(':
			// The power comes after the group, so find it first.
			end, level := p.i, 0
			for ; end < len(p.r); end++ {
				if p.r[end] == '(' {
					level++
				} else if p.r[end] == ')' {
					if level--; level == 0 {
						break
					}
				}
			}
			if end == len(p.r) {
				return errors.New(`missing ")"`)
			}
			start := p.i + 1
			p.i = end + 1
			exp, err := p.exponent()
			if err != nil {
				return err
			}
			after := p.i
			p.i = start
			if err := p.expression(u, scale*sign*exp, depth+1); err != nil {
				return err
			}
			p.i = after
		default:
			j := p.i
			for j < len(p.r) && (unicode.IsLetter(p.r[j]) || p.r[j] == '%' || (p.r[j] == '1' && j == p.i)) {
				j++
			}
			if j == p.i {
				return fmt.Errorf("unexpected %q", string(c))
			}
			name := string(p.r[p.i:j])
			p.i = j
			exp, err := p.exponent()
			if err != nil {
				return err
			}
			// Inside a compound, degC/degF act as temperature differences.
			d, pf, ok := lookup(name)
			if !ok {
				return fmt.Errorf("unknown unit %q", name)
			}
			e := scale * sign * exp
			for b := range d.dim {
				p.dim[b] += int(d.dim[b]) * e
			}
			u.Factor *= math.Pow(d.factor*pf, float64(e))
		}
		sign, pending = 1, false
		terms++
	}
	if terms == 0 {
		return errors.New("is empty")
	}
	if pending {
		return errors.New("ends with an operator")
	}
	return nil
}

// exponent reads an optional power such as "^2", "^-1" or "2".
func (p *parser) exponent() (int, error) {
	caret := p.i < len(p.r) && p.r[p.i] == '^'
	if caret {
		p.i++
	}
	k := p.i
	if k < len(p.r) && p.r[k] == '-' {
		k++
	}
	for k < len(p.r) && p.r[k] >= '0' && p.r[k] <= '9' {
		k++
	}
	text := string(p.r[p.i:k])
	if text == "" && !caret {
		return 1, nil
	}
	v, err := strconv.Atoi(text)
	if err != nil || v > 12 || v < -12 {
		return 0, errors.New("bad exponent")
	}
	p.i = k
	return v, nil
}

// MustUnit is ParseUnit for constants in code; it panics on a bad unit.
func MustUnit(expr string) Unit {
	u, err := ParseUnit(expr)
	if err != nil {
		panic(err)
	}
	return u
}

// ToSI converts v from u into coherent SI.
func (u Unit) ToSI(v float64) float64 { return v*u.Factor + u.Offset }

// FromSI converts a coherent SI value into u.
func (u Unit) FromSI(v float64) float64 { return (v - u.Offset) / u.Factor }

// Compatible reports whether two units measure the same dimension.
func (u Unit) Compatible(o Unit) bool { return u.Dim == o.Dim }

// DimString renders a dimension in base units, "1" when dimensionless.
func DimString(d Dim) string {
	var num, den []string
	for i, e := range d {
		switch {
		case e == 1:
			num = append(num, baseSymbols[i])
		case e > 1:
			num = append(num, fmt.Sprintf("%s^%d", baseSymbols[i], e))
		case e == -1:
			den = append(den, baseSymbols[i])
		case e < -1:
			den = append(den, fmt.Sprintf("%s^%d", baseSymbols[i], -e))
		}
	}
	s := strings.Join(num, "*")
	if s == "" {
		s = "1"
	}
	if len(den) > 0 {
		s += "/" + strings.Join(den, "/")
	}
	return s
}

// Quantity is a number with its unit as written.
type Quantity struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
}

// Split separates "4.7 uF" into 4.7 and "uF".
func Split(s string) (Quantity, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Quantity{}, errors.New("empty quantity")
	}
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := false
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || s[i] == '_') {
		if s[i] != '.' && s[i] != '_' {
			digits = true
		}
		i++
	}
	if !digits {
		return Quantity{}, fmt.Errorf("%q does not start with a number", s)
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(s[:i], "_", ""), 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return Quantity{}, fmt.Errorf("%q: not a finite number", s)
	}
	return Quantity{Value: v, Unit: strings.TrimSpace(s[i:])}, nil
}

// Convert turns a number or a string with a unit into a value expressed in
// want (a unit expression; "" means dimensionless). A bare number is taken to
// already be in want.
func Convert(v any, want string) (float64, error) {
	w, err := ParseUnit(want)
	if err != nil {
		return 0, err
	}
	var q Quantity
	switch x := v.(type) {
	case float64:
		q = Quantity{Value: x}
	case int:
		q = Quantity{Value: float64(x)}
	case string:
		if q, err = Split(x); err != nil {
			return 0, err
		}
	case map[string]any:
		f, ok := x["value"].(float64)
		if !ok {
			return 0, errors.New(`a quantity object needs a numeric "value"`)
		}
		us, _ := x["unit"].(string)
		q = Quantity{Value: f, Unit: us}
	default:
		return 0, fmt.Errorf("expected a number or a quantity string, got %T", v)
	}
	if math.IsNaN(q.Value) || math.IsInf(q.Value, 0) {
		return 0, errors.New("value must be finite")
	}
	if q.Unit == "" {
		return q.Value, nil
	}
	u, err := ParseUnit(q.Unit)
	if err != nil {
		return 0, err
	}
	if !u.Compatible(w) {
		wantName := want
		if wantName == "" {
			wantName = "a plain number"
		}
		return 0, fmt.Errorf("expected %s (%s), got %q (%s)", wantName, DimString(w.Dim), q.Unit, DimString(u.Dim))
	}
	return w.FromSI(u.ToSI(q.Value)), nil
}

var engineering = []struct {
	p string
	f float64
}{{"G", 1e9}, {"M", 1e6}, {"k", 1e3}, {"", 1}, {"m", 1e-3}, {"u", 1e-6}, {"n", 1e-9}, {"p", 1e-12}, {"f", 1e-15}}

// Format renders v (expressed in unit) with 4 significant digits, moving an
// SI prefix onto simple units such as F, ohm, Hz or V.
func Format(v float64, unit string) string {
	num := func(x float64) string { return strconv.FormatFloat(x, 'g', 4, 64) }
	if unit == "" {
		return num(v)
	}
	d, ok := table[unit]
	if ok && d.prefixed && v != 0 && !math.IsInf(v, 0) && !math.IsNaN(v) && unit != "g" && unit != "m" {
		a := math.Abs(v)
		for _, e := range engineering {
			if a >= e.f*0.9995 {
				return num(v/e.f) + " " + e.p + unit
			}
		}
	}
	return num(v) + " " + unit
}

// Known lists the base symbols, for help text and editors.
func Known() []string {
	out := make([]string, 0, len(table))
	for k := range table {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
