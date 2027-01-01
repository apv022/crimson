package electronics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
)

const (
	deckFile = "crimson-circuit.cir"
	rawFile  = "crimson-output.raw"
	maxRaw   = 512 << 20
)

// solution is a finished analysis: its data plus the circuit it came from.
type solution struct {
	c    *Circuit
	p    *rawPlot
	res  *op.Result
	ac   bool
	freq []float64
}

// simulate writes the deck, runs ngspice and refuses results that ngspice
// itself flagged as unsolvable, even when it exits with 0.
func simulate(ctx context.Context, env *op.Env, c *Circuit, analysis string, tran bool, stop float64, points float64, saves []string) (*solution, error) {
	if signals := float64(len(c.Nodes()) + 2*len(c.Components)); points*signals > maxSamples {
		return nil, fmt.Errorf("about %.0f points for %.0f signals is more than Crimson stores; use a larger step or fewer points", points, signals)
	}
	t, err := env.Tool("ngspice")
	if err != nil {
		return nil, err
	}
	deck := c.netlist(analysis, tran, stop, env.Float("reltol"), saves)
	if _, err := env.Write(deckFile, []byte(deck)); err != nil {
		return nil, err
	}
	raw, log, runErr := runDeck(ctx, env, t.ID, deckFile)
	res := &op.Result{Diagnostics: log.diagnostics(deckFile)}
	if runErr != nil {
		if d := log.firstError(); d != "" && ctx.Err() == nil {
			return nil, fmt.Errorf("ngspice could not solve the circuit: %s\n%w", d, runErr)
		}
		return nil, runErr
	}
	if log.singular != "" {
		return nil, fmt.Errorf("the circuit has no unique solution (%s); look for floating nodes, loops of sources and inductors, or conflicting sources", log.singular)
	}
	plots, err := parseRaw(raw)
	if err != nil {
		return nil, err
	}
	p := plots[len(plots)-1]
	if len(p.Data[0]) == 0 {
		return nil, errors.New("ngspice finished without computing any points (see the log)")
	}
	for i, v := range p.Vars {
		for _, x := range p.Data[i] {
			if cmplx.IsNaN(x) || cmplx.IsInf(x) {
				return nil, fmt.Errorf("the solution is not finite (%s); the circuit has no usable solution with these values", v.Name)
			}
		}
	}
	if err := os.Remove(mustPath(env, rawFile)); err != nil {
		return nil, err
	}
	res.Warnings = append(res.Warnings, c.Warnings...)
	if log.fallback {
		res.Warnings = append(res.Warnings, "ngspice needed a fallback method to find the operating point; check that it is the state you expect")
	}
	return &solution{c: c, p: p, res: res}, nil
}

func mustPath(env *op.Env, rel string) string {
	p, _ := env.Path(rel)
	return p
}

// runDeck runs ngspice in batch mode with -n so that no .spiceinit is read.
func runDeck(ctx context.Context, env *op.Env, toolID, deck string) ([]byte, *spiceLog, error) {
	log := &spiceLog{}
	t, err := env.Tool(toolID)
	if err != nil {
		return nil, log, err
	}
	env.Limits.FileMB = 1024
	env.Logf("ngspice -n -b -r %s %s", rawFile, deck)
	_, err = env.Exec(ctx, t, sandbox.Cmd{Args: []string{"-n", "-b", "-r", rawFile, deck}, Stdin: strings.NewReader(""), Stdout: log, Stderr: log})
	if err != nil {
		return nil, log, err
	}
	raw, err := env.Read(rawFile, maxRaw)
	if errors.Is(err, os.ErrNotExist) {
		return nil, log, nil
	}
	return raw, log, err
}

// spiceLog watches what ngspice prints for its failure signs.
type spiceLog struct {
	singular string
	fallback bool
	errors   []string
	found    []op.Diagnostic
}

var (
	errorLineRe = regexp.MustCompile(`(?i)^\s*error on line (\d+)`)
	errorRe     = regexp.MustCompile(`(?i)(^\s*(fatal )?error\b|doanalyses:|run simulation\(s\) aborted|timestep too small|can't find model|unknown parameter|no convergence|iteration limit)`)
)

func (l *spiceLog) Write(b []byte) (int, error) {
	for _, s := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		s = strings.TrimSpace(s)
		low := strings.ToLower(s)
		if strings.Contains(low, "singular matrix") && l.singular == "" {
			l.singular = strings.TrimSpace(strings.TrimPrefix(s, "Warning:"))
		}
		if strings.Contains(low, "source stepping failed") || strings.Contains(low, "transient op started") {
			l.fallback = true
		}
		if errorRe.MatchString(s) && len(l.found) < 50 {
			d := op.Diagnostic{Severity: "error", Message: clip(s, 300)}
			if m := errorLineRe.FindStringSubmatch(s); m != nil {
				d.Line, _ = strconv.Atoi(m[1])
			}
			l.found = append(l.found, d)
			l.errors = append(l.errors, clip(s, 300))
		}
	}
	return len(b), nil
}

func (l *spiceLog) firstError() string {
	for _, e := range l.errors {
		if !strings.Contains(strings.ToLower(e), "not parsed") && !strings.Contains(e, "aborted") {
			return e
		}
	}
	return ""
}

func (l *spiceLog) diagnostics(file string) []op.Diagnostic {
	out := slices.Clone(l.found)
	for i := range out {
		if out[i].Line > 0 {
			out[i].File = file
		}
	}
	return out
}

// signal is a parsed request: a node voltage, a difference or a current.
type signal struct {
	Name string // V(out), V(a,b), I(R1)
	Unit string
	a, b string
	part *Component
}

var (
	voltRe = regexp.MustCompile(`(?i)^v\(\s*([^(),\s]+)\s*(?:,\s*([^(),\s]+)\s*)?\)$`)
	currRe = regexp.MustCompile(`(?i)^i\(\s*([A-Za-z0-9_]+)\s*\)$`)
)

func (c *Circuit) signal(s string) (signal, error) {
	s = strings.TrimSpace(s)
	if m := currRe.FindStringSubmatch(s); m != nil {
		p := c.part(m[1])
		if p == nil {
			return signal{}, fmt.Errorf("signal %s: there is no component %s", clip(s, 60), m[1])
		}
		return signal{Name: "I(" + p.Ref + ")", Unit: "A", part: p}, nil
	}
	a, b := s, "0"
	if m := voltRe.FindStringSubmatch(s); m != nil {
		a = m[1]
		if m[2] != "" {
			b = m[2]
		}
	}
	nodes := append(c.Nodes(), "0")
	for _, n := range []*string{&a, &b} {
		v, err := normNode(*n)
		if err != nil || !slices.Contains(nodes, v) {
			return signal{}, fmt.Errorf("signal %q: there is no node %q (nodes: %s)", clip(s, 60), clip(*n, 40), clip(strings.Join(c.Nodes(), ", "), 300))
		}
		*n = v
	}
	name := "V(" + a + ")"
	if b != "0" {
		name = "V(" + a + "," + b + ")"
	}
	return signal{Name: name, Unit: "V", a: a, b: b}, nil
}

// output picks the signal that metrics describe.
func (c *Circuit) output(s string) (signal, error) {
	if s != "" {
		return c.signal(s)
	}
	nodes := c.Nodes()
	for _, n := range []string{"out", "vout"} {
		if slices.Contains(nodes, n) {
			return c.signal(n)
		}
	}
	fixed := groups{}
	for _, p := range c.Components {
		if p.Kind == "V" {
			fixed.join(p.N[0], p.N[1])
		}
	}
	for _, n := range slices.Backward(nodes) {
		if fixed.find(n) != fixed.find("0") {
			return c.signal(n)
		}
	}
	return c.signal(nodes[len(nodes)-1])
}

// signals lists what to plot, the output first.
func (c *Circuit) signals(env *op.Env, out signal) ([]signal, error) {
	list := []signal{out}
	add := func(s signal) {
		if !slices.ContainsFunc(list, func(x signal) bool { return x.Name == s.Name }) {
			list = append(list, s)
		}
	}
	var want []string
	if err := env.Decode("signals", &want); err != nil {
		return nil, err
	}
	if len(want) > 40 {
		return nil, errors.New("at most 40 signals")
	}
	for _, w := range want {
		s, err := c.signal(w)
		if err != nil {
			return nil, err
		}
		add(s)
	}
	if len(want) == 0 {
		for _, n := range c.Nodes() {
			if len(list) >= 12 {
				break
			}
			s, _ := c.signal(n)
			add(s)
		}
	}
	return list, nil
}

// deviceCurrent names the ngspice vector for a current that is neither a
// branch of the matrix nor simple arithmetic.
func (p *Component) deviceCurrent() string {
	q := map[string]string{"C": "i", "D": "id", "Q": "ic", "M": "id", "I": "current"}[p.Kind]
	if q == "" {
		return ""
	}
	return "@" + strings.ToLower(p.Ref) + "[" + q + "]"
}

func savesFor(list []signal) []string {
	var out []string
	for _, s := range list {
		if s.part != nil {
			if v := s.part.deviceCurrent(); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func (s *solution) volts(node string) ([]complex128, error) {
	if node == "0" {
		return make([]complex128, len(s.p.Data[0])), nil
	}
	return s.p.get("v(" + node + ")")
}

// eval computes a signal. Currents flow from the first terminal through the
// part to the second; for Q and M they flow into the collector or drain, and
// for an op-amp into its output.
func (s *solution) eval(sig signal) ([]complex128, error) {
	if sig.part == nil {
		a, err := s.volts(sig.a)
		if err != nil {
			return nil, err
		}
		b, err := s.volts(sig.b)
		if err != nil {
			return nil, err
		}
		return zip(a, b, func(x, y complex128, _ int) complex128 { return x - y }), nil
	}
	p := sig.part
	across := func(f func(v complex128, i int) complex128) ([]complex128, error) {
		a, err := s.volts(p.N[0])
		if err != nil {
			return nil, err
		}
		b, err := s.volts(p.N[1])
		if err != nil {
			return nil, err
		}
		return zip(a, b, func(x, y complex128, i int) complex128 { return f(x-y, i) }), nil
	}
	switch {
	case p.Kind == "R":
		return across(func(v complex128, _ int) complex128 { return v / complex(p.Value, 0) })
	case p.Kind == "V" || p.Kind == "L" || p.Kind == "OPAMP":
		return s.p.get("i(" + strings.ToLower(p.spiceName()) + ")")
	case p.Kind == "C" && s.ac:
		return across(func(v complex128, i int) complex128 { return v * complex(0, 2*math.Pi*s.freq[i]*p.Value) })
	case s.ac && p.Kind == "I":
		out := make([]complex128, len(s.freq))
		for i := range out {
			out[i] = cmplx.Rect(p.AC, p.ACPhase*math.Pi/180)
		}
		return out, nil
	case s.ac:
		return nil, fmt.Errorf("%s: device currents are not available in a frequency response; measure the current through a series resistor or 0 V source", sig.Name)
	}
	return s.p.get("i(" + p.deviceCurrent() + ")")
}

func zip(a, b []complex128, f func(x, y complex128, i int) complex128) []complex128 {
	out := make([]complex128, len(a))
	for i := range a {
		out[i] = f(a[i], b[i], i)
	}
	return out
}

// writeCSV saves the plotted signals at full resolution.
func writeCSV(env *op.Env, x column, cols []column) error {
	var b strings.Builder
	b.WriteString(quoteCSV(x.name))
	for _, c := range cols {
		b.WriteString("," + quoteCSV(c.name))
	}
	b.WriteByte('\n')
	for i := range x.data {
		b.WriteString(num(x.data[i]))
		for _, c := range cols {
			b.WriteString("," + num(c.data[i]))
		}
		b.WriteByte('\n')
	}
	_, err := env.Write("results.csv", []byte(b.String()))
	return err
}

type column struct {
	name string
	data []float64
}

func quoteCSV(s string) string {
	if strings.ContainsAny(s, ",\"\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}
