// Package spice holds Crimson's circuit model (two-terminal R/L/C/V), the
// netlist generator, the .cir importer and the ngspice adapter.
package spice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/runs"
	"github.com/apv022/crimson/internal/solver"
)

// Part is one two-terminal component.
type Part struct {
	Ref        string  `json:"ref"`
	Kind       string  `json:"kind"`
	N1         string  `json:"n1"`
	N2         string  `json:"n2"`
	Value      float64 `json:"value"`
	SourceMode string  `json:"sourceMode,omitempty"` // V only: "step" or "dc"
}

// Circuit is the .crimson-circuit.json document (version 1 from the
// prototype stays readable; title and probes are optional additions).
type Circuit struct {
	Version    int     `json:"version"`
	Title      string  `json:"title,omitempty"`
	Components []Part  `json:"components"`
	Duration   float64 `json:"duration"`
	TimeStep   float64 `json:"timeStep"`
	Probes     []string `json:"probes,omitempty"`
}

var (
	nodeRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
)

func normNode(ref, v string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(v))
	if n == "gnd" || n == "ground" {
		return "0", nil
	}
	if n != "0" && !nodeRe.MatchString(n) {
		return "", fmt.Errorf("%s: invalid node name %q (use letters, digits, _; 0 or gnd is ground)", ref, v)
	}
	return n, nil
}

// Normalize validates and canonicalizes a circuit.
func Normalize(in Circuit) (Circuit, error) {
	out := Circuit{Version: 1, Title: in.Title, Duration: in.Duration, TimeStep: in.TimeStep, Probes: in.Probes}
	if out.Duration == 0 {
		out.Duration = 0.02
	}
	if out.TimeStep == 0 {
		out.TimeStep = 1e-4
	}
	if !(out.Duration > 0) || !(out.TimeStep > 0) || math.IsInf(out.Duration, 0) || out.Duration/out.TimeStep > 200000 {
		return out, errors.New("transient stop time and step must be positive, with at most 200,000 steps")
	}
	if len(in.Components) < 2 || len(in.Components) > 200 {
		return out, errors.New("a circuit needs 2 to 200 components")
	}
	refs := map[string]bool{}
	for i, p := range in.Components {
		kind := strings.ToUpper(strings.TrimSpace(p.Kind))
		if kind != "R" && kind != "L" && kind != "C" && kind != "V" {
			return out, fmt.Errorf("component %d: only R, L, C and V are supported for now", i+1)
		}
		ref := strings.ToUpper(strings.TrimSpace(p.Ref))
		if ref == "" {
			ref = fmt.Sprintf("%s%d", kind, i+1)
		}
		if !regexp.MustCompile(`^` + kind + `[A-Z0-9_]+$`).MatchString(ref) {
			return out, fmt.Errorf("%s: a %s reference must start with %s and use letters, digits or _", ref, kind, kind)
		}
		if refs[ref] {
			return out, fmt.Errorf("duplicate reference %s", ref)
		}
		refs[ref] = true
		n1, err := normNode(ref, p.N1)
		if err != nil {
			return out, err
		}
		n2, err := normNode(ref, p.N2)
		if err != nil {
			return out, err
		}
		if n1 == n2 {
			return out, fmt.Errorf("%s: both terminals are on node %s", ref, n1)
		}
		if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) || (kind != "V" && p.Value <= 0) {
			return out, fmt.Errorf("%s: value must be a finite positive number", ref)
		}
		np := Part{Ref: ref, Kind: kind, N1: n1, N2: n2, Value: p.Value}
		if kind == "V" {
			np.SourceMode = "step"
			if p.SourceMode == "dc" {
				np.SourceMode = "dc"
			}
		}
		out.Components = append(out.Components, np)
	}
	hasV := false
	parent := map[string]string{}
	var find func(string) string
	find = func(n string) string {
		if _, ok := parent[n]; !ok {
			parent[n] = n
		}
		if parent[n] != n {
			parent[n] = find(parent[n])
		}
		return parent[n]
	}
	for _, p := range out.Components {
		if p.Kind == "V" {
			hasV = true
		}
		parent[find(p.N1)] = find(p.N2)
	}
	if !hasV {
		return out, errors.New("the circuit needs at least one voltage source")
	}
	if _, ok := parent["0"]; !ok {
		return out, errors.New("the circuit has no ground (node 0 or gnd)")
	}
	g := find("0")
	for n := range parent {
		if find(n) != g {
			return out, fmt.Errorf("node %s is not connected to ground", n)
		}
	}
	return out, nil
}

// Nodes lists non-ground nodes in sorted order.
func Nodes(c Circuit) []string {
	set := map[string]bool{}
	for _, p := range c.Components {
		for _, n := range []string{p.N1, p.N2} {
			if n != "0" {
				set[n] = true
			}
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'g', 12, 64) }

// Netlist renders a batch-mode transient netlist that writes results.dat.
func Netlist(c Circuit, outFile string) (string, []string) {
	vectors := []string{}
	for _, n := range Nodes(c) {
		vectors = append(vectors, "v("+n+")")
	}
	for _, p := range c.Components {
		if p.Kind == "V" {
			vectors = append(vectors, "i("+strings.ToLower(p.Ref)+")")
		}
	}
	var b strings.Builder
	title := c.Title
	if title == "" {
		title = "Crimson circuit"
	}
	fmt.Fprintf(&b, "* %s (generated by Crimson)\n", strings.ReplaceAll(title, "\n", " "))
	for _, p := range c.Components {
		val := fmtNum(p.Value)
		if p.Kind == "V" {
			src := "DC " + val
			if p.SourceMode != "dc" {
				src = fmt.Sprintf("PULSE(0 %s 0 1n 1n %s %s)", val, fmtNum(c.Duration), fmtNum(c.Duration*2))
			}
			fmt.Fprintf(&b, "%s %s %s %s\n", p.Ref, p.N1, p.N2, src)
		} else {
			fmt.Fprintf(&b, "%s %s %s %s\n", p.Ref, p.N1, p.N2, val)
		}
	}
	// interp puts every run on the same time grid (one sample per step),
	// so runs of a sweep line up when compared or exported.
	fmt.Fprintf(&b, ".options interp\n.control\nset wr_singlescale\nset wr_vecnames\ntran %s %s\nwrdata %s %s\n.endc\n.end\n",
		fmtNum(c.TimeStep), fmtNum(c.Duration), outFile, strings.Join(vectors, " "))
	return b.String(), vectors
}

// ParseWrdata converts ngspice's wrdata table into signals.
func ParseWrdata(text string) ([]runs.Signal, error) {
	var rows []string
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		if strings.TrimSpace(l) != "" {
			rows = append(rows, l)
		}
	}
	if len(rows) < 2 {
		return nil, errors.New("ngspice produced no transient samples")
	}
	header := strings.Fields(rows[0])
	if len(header) < 2 || strings.ToLower(header[0]) != "time" {
		return nil, fmt.Errorf("unexpected ngspice data header: %s", rows[0])
	}
	t := []float64{}
	cols := make([][]float64, len(header)-1)
rowLoop:
	for _, r := range rows[1:] {
		f := strings.Fields(r)
		if len(f) != len(header) {
			continue
		}
		vals := make([]float64, len(f))
		for i, s := range f {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue rowLoop
			}
			vals[i] = v
		}
		t = append(t, vals[0])
		for i := range cols {
			cols[i] = append(cols[i], vals[i+1])
		}
	}
	if len(t) == 0 {
		return nil, errors.New("ngspice output had no numeric rows")
	}
	vRe := regexp.MustCompile(`(?i)^v\((.+)\)$`)
	iRe := regexp.MustCompile(`(?i)^i\((.+)\)$`)
	out := []runs.Signal{}
	for i, name := range header[1:] {
		s := runs.Signal{Label: name, Time: t, Values: cols[i], XLabel: "time", XUnit: "s"}
		if m := vRe.FindStringSubmatch(name); m != nil {
			s.Label, s.Unit = "V("+m[1]+")", "V"
		} else if m := iRe.FindStringSubmatch(name); m != nil {
			s.Label, s.Unit = "I("+strings.ToUpper(m[1])+")", "A"
		}
		out = append(out, s)
	}
	return out, nil
}

// Simulate runs one transient analysis in a throwaway temp folder.
func Simulate(ctx context.Context, c Circuit, log io.Writer) ([]runs.Signal, map[string]any, error) {
	c, err := Normalize(c)
	if err != nil {
		return nil, nil, err
	}
	ng, err := solver.Ngspice()
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "crimson-ngspice-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	netlist, _ := Netlist(c, "results.dat")
	if err := os.WriteFile(filepath.Join(dir, "circuit.cir"), []byte(netlist), 0o644); err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(ng, "-b", "circuit.cir")
	cmd.Dir = dir
	fmt.Fprintf(log, "$ ngspice -b circuit.cir\n")
	res, err := solver.Run(ctx, cmd, nil, log, true, 60*time.Second)
	if err != nil {
		return nil, nil, err
	}
	if res.ExitCode != 0 {
		return nil, nil, fmt.Errorf("ngspice exited with code %d (see output)", res.ExitCode)
	}
	data, err := os.ReadFile(filepath.Join(dir, "results.dat"))
	if err != nil {
		return nil, nil, errors.New("ngspice finished but wrote no results (see output)")
	}
	sigs, err := ParseWrdata(string(data))
	if err != nil {
		return nil, nil, err
	}
	meta := map[string]any{"solver": "ngspice", "analysis": "transient", "duration_s": c.Duration, "time_step_s": c.TimeStep, "netlist": netlist}
	return sigs, meta, nil
}

var suffixes = map[string]float64{"t": 1e12, "g": 1e9, "meg": 1e6, "k": 1e3, "m": 1e-3, "u": 1e-6, "µ": 1e-6, "n": 1e-9, "p": 1e-12, "f": 1e-15}
var numRe = regexp.MustCompile(`(?i)^([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?)(meg|[tgkmuµnpf])?[a-zΩ]*$`)

// ParseNumber parses SPICE scalars like 10k, 4.7u, 2meg.
func ParseNumber(s string) (float64, error) {
	m := numRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("not a SPICE number: %q", s)
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	if mul, ok := suffixes[strings.ToLower(m[2])]; ok {
		v *= mul
	}
	return v, nil
}

// Parse reads either a Crimson circuit JSON or a simple .cir netlist.
func Parse(text, name string) (Circuit, error) {
	t := strings.TrimSpace(text)
	if strings.HasSuffix(strings.ToLower(name), ".json") || strings.HasPrefix(t, "{") {
		var c Circuit
		if err := json.Unmarshal([]byte(text), &c); err != nil {
			return c, fmt.Errorf("circuit JSON: %w", err)
		}
		if c.Duration == 0 {
			c.Duration = 0.02
		}
		if c.TimeStep == 0 {
			c.TimeStep = 1e-4
		}
		return c, nil
	}
	return ImportNetlist(text)
}

// ImportNetlist reads the supported R/L/C/V subset of a SPICE netlist.
func ImportNetlist(text string) (Circuit, error) {
	c := Circuit{Version: 1, Duration: 0.02, TimeStep: 1e-4}
	inControl := false
	pulseRe := regexp.MustCompile(`(?i)\bPULSE\s*\(\s*\S+\s+([^\s()]+)`)
	dcRe := regexp.MustCompile(`(?i)\bDC\s+(\S+)`)
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if i == 0 && strings.HasPrefix(line, "*") {
			c.Title = strings.TrimSpace(strings.TrimPrefix(line, "*"))
			c.Title = strings.TrimSuffix(c.Title, " (generated by Crimson)")
		}
		if line == "" || strings.HasPrefix(line, "*") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "$") {
			continue
		}
		f := strings.Fields(line)
		low := strings.ToLower(f[0])
		switch {
		case low == ".control":
			inControl = true
			continue
		case low == ".endc":
			inControl = false
			continue
		case low == ".tran" || low == "tran":
			if len(f) < 3 {
				return c, fmt.Errorf("line %d: .tran needs a step and a stop time", i+1)
			}
			var err error
			if c.TimeStep, err = ParseNumber(f[1]); err != nil {
				return c, fmt.Errorf("line %d: %v", i+1, err)
			}
			if c.Duration, err = ParseNumber(f[2]); err != nil {
				return c, fmt.Errorf("line %d: %v", i+1, err)
			}
			continue
		}
		if inControl || strings.HasPrefix(line, ".") {
			continue
		}
		kind := strings.ToUpper(f[0][:1])
		if (kind != "R" && kind != "L" && kind != "C" && kind != "V") || len(f) < 4 {
			if i == 0 {
				c.Title = line // SPICE treats the first line as a title
				continue
			}
			return c, fmt.Errorf("line %d: only two-terminal R, L, C and V elements are supported for now", i+1)
		}
		p := Part{Ref: strings.ToUpper(f[0]), Kind: kind, N1: f[1], N2: f[2]}
		rest := strings.Join(f[3:], " ")
		var err error
		if kind == "V" {
			if m := dcRe.FindStringSubmatch(rest); m != nil {
				p.Value, err = ParseNumber(m[1])
				p.SourceMode = "dc"
			} else if m := pulseRe.FindStringSubmatch(rest); m != nil {
				p.Value, err = ParseNumber(m[1])
				p.SourceMode = "step"
			} else {
				p.Value, err = ParseNumber(f[3])
				p.SourceMode = "dc"
			}
		} else {
			p.Value, err = ParseNumber(f[3])
		}
		if err != nil {
			return c, fmt.Errorf("line %d: %v", i+1, err)
		}
		c.Components = append(c.Components, p)
	}
	if len(c.Components) < 2 {
		return c, errors.New("no supported R/L/C/V components found in the netlist")
	}
	return c, nil
}
