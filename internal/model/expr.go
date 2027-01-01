package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/apv022/crimson/internal/units"
)

// An equation is text that starts with "=", such as "= rho*area*length". It
// uses the experiment's parameters and keeps track of dimensions. Angles
// count as plain numbers here, since rad is dimensionless in such formulas.

type term struct {
	v   float64
	dim units.Dim
}

const angleDim = 7 // index of the plane angle in units.Dim

func flatDim(d units.Dim) units.Dim { d[angleDim] = 0; return d }

const maxParameters = 200

// parameters resolves the named values of the experiment, which may be
// equations of one another.
func (c *compiler) parameters(v any) {
	m, ok := v.(map[string]any)
	if !ok {
		if v != nil {
			c.fail("parameters", "", "expected an object")
		}
		return
	}
	if len(m) > maxParameters {
		c.fail("parameters", "", "at most %d parameters", maxParameters)
		return
	}
	c.rawParams, c.params = m, map[string]*term{}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		if !isName(k) || functions[k] != nil || k == "pi" {
			c.fail("parameters."+clip(k, 40), "use letters, digits and _", "this name cannot be used")
			continue
		}
		if _, err := c.parameter(k); err != nil {
			c.fail("parameters."+k, "", "%v", err)
		}
	}
}

func isName(s string) bool {
	for i, r := range s {
		if r != '_' && !(r < 128 && unicode.IsLetter(r)) && !(i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != "" && len(s) <= 60
}

func (c *compiler) parameter(name string) (term, error) {
	if t, ok := c.params[name]; ok {
		if t == nil {
			return term{}, fmt.Errorf("the parameter %q depends on itself", name)
		}
		return *t, nil
	}
	raw, ok := c.rawParams[name]
	if !ok {
		return term{}, fmt.Errorf("there is no parameter %q", clip(name, 40))
	}
	c.params[name] = nil
	defer func() {
		if c.params[name] == nil {
			delete(c.params, name)
		}
	}()
	var t term
	switch x := raw.(type) {
	case float64:
		t.v = x
	case string:
		if expr, ok := strings.CutPrefix(strings.TrimSpace(x), "="); ok {
			var err error
			if t, err = c.expression(expr); err != nil {
				return t, err
			}
			break
		}
		q, err := units.Split(x)
		if err != nil {
			return t, err
		}
		u, err := units.ParseUnit(q.Unit)
		if err != nil {
			return t, err
		}
		t = term{u.ToSI(q.Value), flatDim(u.Dim)}
	default:
		return t, errors.New("expected a number, a quantity or an equation")
	}
	c.params[name] = &t
	return t, nil
}

// evaluate computes an equation and checks that its dimension fits unit.
func (c *compiler) evaluate(expr, unit string) (float64, error) {
	t, err := c.expression(expr)
	if err != nil {
		return 0, err
	}
	u, err := units.ParseUnit(unit)
	if err != nil {
		return 0, err
	}
	if flatDim(u.Dim) != t.dim {
		return 0, fmt.Errorf("the equation gives %s, expected %s (%s)", units.DimString(t.dim), orPlain(unit), units.DimString(u.Dim))
	}
	return u.FromSI(t.v), nil
}

func (c *compiler) expression(s string) (term, error) {
	if len(s) > 500 {
		return term{}, errors.New("the equation is too long")
	}
	p := &exprParser{c: c, s: s}
	c.exprDepth++
	defer func() { c.exprDepth-- }()
	if c.exprDepth > 30 {
		return term{}, errors.New("the parameters are nested too deeply")
	}
	t, err := p.sum(0)
	if err != nil {
		return t, fmt.Errorf("equation %q: %w", clip(strings.TrimSpace(s), 80), err)
	}
	if p.space(); p.i < len(p.s) {
		return t, fmt.Errorf("equation %q: unexpected %q", clip(strings.TrimSpace(s), 80), clip(p.s[p.i:], 20))
	}
	if math.IsNaN(t.v) || math.IsInf(t.v, 0) {
		return t, fmt.Errorf("equation %q: the result is not finite", clip(strings.TrimSpace(s), 80))
	}
	return t, nil
}

var functions = map[string]func(float64) float64{
	"sqrt": math.Sqrt, "sin": math.Sin, "cos": math.Cos, "tan": math.Tan, "asin": math.Asin, "acos": math.Acos,
	"atan": math.Atan, "exp": math.Exp, "ln": math.Log, "abs": math.Abs,
}

type exprParser struct {
	c *compiler
	s string
	i int
}

func (p *exprParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *exprParser) eat(chars string) byte {
	if p.space(); p.i < len(p.s) && strings.IndexByte(chars, p.s[p.i]) >= 0 {
		p.i++
		return p.s[p.i-1]
	}
	return 0
}

func (p *exprParser) sum(depth int) (term, error) {
	if depth > 30 {
		return term{}, errors.New("too many parentheses")
	}
	a, err := p.product(depth)
	for err == nil {
		op := p.eat("+-")
		if op == 0 {
			break
		}
		var b term
		if b, err = p.product(depth); err != nil {
			break
		}
		if a.dim != b.dim {
			return a, fmt.Errorf("cannot add %s and %s", units.DimString(a.dim), units.DimString(b.dim))
		}
		if op == '-' {
			b.v = -b.v
		}
		a.v += b.v
	}
	return a, err
}

func (p *exprParser) product(depth int) (term, error) {
	a, err := p.signed(depth)
	for err == nil {
		op := p.eat("*/")
		if op == 0 {
			break
		}
		var b term
		if b, err = p.signed(depth); err != nil {
			break
		}
		sign := 1
		if op == '/' {
			sign, b.v = -1, 1/b.v
		}
		a.v *= b.v
		a.dim, err = combine(a.dim, b.dim, sign)
	}
	return a, err
}

func combine(a, b units.Dim, n int) (units.Dim, error) {
	for i := range a {
		e := int(a[i]) + n*int(b[i])
		if e > 100 || e < -100 {
			return a, errors.New("the dimension is out of range")
		}
		a[i] = int8(e)
	}
	return a, nil
}

func (p *exprParser) signed(depth int) (term, error) {
	neg := false
	for op := p.eat("+-"); op != 0; op = p.eat("+-") {
		neg = neg != (op == '-')
	}
	t, err := p.power(depth)
	if neg {
		t.v = -t.v
	}
	return t, err
}

func (p *exprParser) power(depth int) (term, error) {
	a, err := p.atom(depth)
	if err != nil || p.eat("^") == 0 {
		return a, err
	}
	sign := 1.0
	if p.eat("-") != 0 {
		sign = -1
	}
	b, err := p.atom(depth)
	if err != nil {
		return a, err
	}
	if b.dim != (units.Dim{}) {
		return a, errors.New("an exponent must be a plain number")
	}
	n := sign * b.v
	if a.dim != (units.Dim{}) {
		if n != math.Trunc(n) || math.Abs(n) > 12 {
			return a, errors.New("a quantity with a unit takes a whole exponent up to 12")
		}
		if a.dim, err = combine(units.Dim{}, a.dim, int(n)); err != nil {
			return a, err
		}
	}
	a.v = math.Pow(a.v, n)
	return a, nil
}

func (p *exprParser) atom(depth int) (term, error) {
	p.space()
	if p.i >= len(p.s) {
		return term{}, errors.New("it ends too early")
	}
	if p.eat("(") != 0 {
		t, err := p.sum(depth + 1)
		if err == nil && p.eat(")") == 0 {
			err = errors.New(`missing ")"`)
		}
		return t, err
	}
	start := p.i
	if ch := p.s[p.i]; ch >= '0' && ch <= '9' || ch == '.' {
		q := p.i
		for q < len(p.s) && (p.s[q] >= '0' && p.s[q] <= '9' || p.s[q] == '.') {
			q++
		}
		if q < len(p.s) && (p.s[q] == 'e' || p.s[q] == 'E') {
			k := q + 1
			if k < len(p.s) && (p.s[k] == '+' || p.s[k] == '-') {
				k++
			}
			if k < len(p.s) && p.s[k] >= '0' && p.s[k] <= '9' {
				for q = k; q < len(p.s) && p.s[q] >= '0' && p.s[q] <= '9'; q++ {
				}
			}
		}
		v, err := units.Split(p.s[start:q])
		if err != nil || v.Unit != "" {
			return term{}, fmt.Errorf("%q is not a number", p.s[start:q])
		}
		p.i = q
		return term{v: v.Value}, nil
	}
	for p.i < len(p.s) && (p.s[p.i] == '_' || p.s[p.i] < 128 && (unicode.IsLetter(rune(p.s[p.i])) || unicode.IsDigit(rune(p.s[p.i])))) {
		p.i++
	}
	name := p.s[start:p.i]
	if name == "" {
		return term{}, fmt.Errorf("unexpected %q", clip(p.s[p.i:], 10))
	}
	if name == "pi" {
		return term{v: math.Pi}, nil
	}
	f := functions[name]
	if f == nil {
		return p.c.parameter(name)
	}
	if p.eat("(") == 0 {
		return term{}, fmt.Errorf("%s needs parentheses", name)
	}
	t, err := p.sum(depth + 1)
	if err != nil {
		return t, err
	}
	if p.eat(")") == 0 {
		return t, errors.New(`missing ")"`)
	}
	switch name {
	case "abs":
	case "sqrt":
		for i, e := range t.dim {
			if e%2 != 0 {
				return t, fmt.Errorf("the square root of %s has no unit", units.DimString(t.dim))
			}
			t.dim[i] = e / 2
		}
	default:
		if t.dim != (units.Dim{}) {
			return t, fmt.Errorf("%s needs a plain number, not %s", name, units.DimString(t.dim))
		}
	}
	t.v = f(t.v)
	return t, nil
}
