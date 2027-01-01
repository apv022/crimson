// Package study reads and writes simulation configurations: which operation
// to run, its parameters, an optional sweep or optimization, checks and the
// assumptions behind them. Studies live in <project>/studies/*.json.
package study

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/units"
)

// Format of study files.
const Format = "crimson-study/1"

// MaxRuns bounds a sweep.
const MaxRuns = 500

// Study is one configuration.
type Study struct {
	ID          string         `json:"id,omitempty"` // file name without .json
	Format      string         `json:"format"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	Operation   string         `json:"operation"`
	Params      map[string]any `json:"params"`
	Sweep       *Sweep         `json:"sweep,omitempty"`
	Optimize    *Optimize      `json:"optimize,omitempty"`
	Convergence *Convergence   `json:"convergence,omitempty"`
	Checks      []checks.Check `json:"checks,omitempty"`
	Assumptions []string       `json:"assumptions,omitempty"`
	// Then chains further operations after this one (docs/LAB.md).
	Then []Stage `json:"then,omitempty"`
}

// Sweep runs the study once per value of one parameter.
type Sweep struct {
	Param  string `json:"param"`
	Values []any  `json:"values,omitempty"`
	From   any    `json:"from,omitempty"`
	To     any    `json:"to,omitempty"`
	Steps  int    `json:"steps,omitempty"`
	Log    bool   `json:"log,omitempty"`
}

// Optimize searches one parameter for the best metric by golden section.
type Optimize struct {
	Param  string `json:"param"`
	From   any    `json:"from"`
	To     any    `json:"to"`
	Metric string `json:"metric"`
	Goal   string `json:"goal"`             // min, max or target
	Target any    `json:"target,omitempty"` // for goal target
	Runs   int    `json:"runs,omitempty"`   // at most this many solver runs (default 20)
}

// Convergence analyses a sweep over a resolution parameter.
type Convergence struct {
	Metric string `json:"metric"`
	// Size is "h" when smaller values are finer (element size) and "n" when
	// larger values are finer (element counts).
	Size string `json:"size,omitempty"`
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,80}$`)

// PathFor is the project file of study id.
func PathFor(id string) (string, error) {
	id = strings.TrimSuffix(id, ".json")
	id = strings.TrimPrefix(id, "studies/")
	if !idRe.MatchString(id) || strings.Contains(id, "..") {
		return "", fmt.Errorf("study name %q: use letters, digits, spaces, . _ -", id)
	}
	return path.Join("studies", id+".json"), nil
}

// Parse decodes a study and checks its shape (not its parameters).
func Parse(data []byte) (*Study, error) {
	var s Study
	if err := jsonx.Strict(data, &s); err != nil {
		return nil, fmt.Errorf("study: %w", err)
	}
	if s.Format == "" {
		s.Format = Format
	}
	if s.Format != Format {
		return nil, fmt.Errorf("study: unknown format %q", s.Format)
	}
	if s.Operation == "" {
		return nil, errors.New("study: missing operation")
	}
	if s.Params == nil {
		s.Params = map[string]any{}
	}
	for _, c := range s.Checks {
		if err := c.Validate(); err != nil {
			return nil, err
		}
	}
	return &s, nil
}

// Load reads a study from a project.
func Load(p *project.Project, id string) (*Study, error) {
	rel, err := PathFor(id)
	if err != nil {
		return nil, err
	}
	b, err := p.ReadBytes(rel, 1<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no study %q (studies/%s)", id, path.Base(rel))
	}
	if err != nil {
		return nil, err
	}
	s, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	s.ID = strings.TrimSuffix(path.Base(rel), ".json")
	return s, nil
}

// Save writes a study file.
func Save(p *project.Project, id string, s *Study) error {
	rel, err := PathFor(id)
	if err != nil {
		return err
	}
	c := *s
	c.ID = ""
	c.Format = Format
	b, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return err
	}
	return p.WriteBytes(rel, append(b, '\n'))
}

// Summary describes one study file.
type Summary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Operation string `json:"operation,omitempty"`
	Sweep     bool   `json:"sweep,omitempty"`
	Checks    int    `json:"checks,omitempty"`
	Error     string `json:"error,omitempty"`
}

// List reads the study files of a project.
func List(p *project.Project) ([]Summary, error) {
	dir, err := p.Resolve("studies", false)
	if errors.Is(err, fs.ErrNotExist) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	for _, it := range items {
		name := it.Name()
		if it.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		s, err := Load(p, id)
		if err != nil {
			out = append(out, Summary{ID: id, Title: id, Error: err.Error()})
			continue
		}
		title := s.Title
		if title == "" {
			title = id
		}
		out = append(out, Summary{ID: id, Title: title, Operation: s.Operation, Sweep: s.Sweep != nil, Checks: len(s.Checks)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Validate checks the study against its operation's parameters and returns
// the resolved parameters.
func (s *Study) Validate() (op.Operation, map[string]any, error) {
	o, ok := op.Get(s.Operation)
	if !ok {
		return nil, nil, fmt.Errorf("unknown operation %q", s.Operation)
	}
	spec := o.Spec()
	resolved, err := spec.Params.ResolveObject(s.Params)
	if err != nil {
		return nil, nil, err
	}
	if s.Sweep != nil && s.Optimize != nil {
		return nil, nil, errors.New("a study can sweep or optimize, not both")
	}
	if s.Sweep != nil {
		values, err := s.Sweep.Expand()
		if err != nil {
			return nil, nil, err
		}
		for _, v := range values {
			p, err := Set(s.Params, s.Sweep.Param, v)
			if err != nil {
				return nil, nil, err
			}
			if _, err := spec.Params.ResolveObject(p); err != nil {
				return nil, nil, fmt.Errorf("sweep value %v: %w", v, err)
			}
		}
	}
	if o := s.Optimize; o != nil {
		if o.Metric == "" || (o.Goal != "min" && o.Goal != "max" && o.Goal != "target") {
			return nil, nil, errors.New(`optimize needs a metric and a goal of "min", "max" or "target"`)
		}
		if o.Goal == "target" && o.Target == nil {
			return nil, nil, errors.New("optimize: a target goal needs a target")
		}
		for _, v := range []any{o.From, o.To} {
			p, err := Set(s.Params, o.Param, v)
			if err != nil {
				return nil, nil, err
			}
			if _, err := spec.Params.ResolveObject(p); err != nil {
				return nil, nil, fmt.Errorf("optimize bound %v: %w", v, err)
			}
		}
	}
	if s.Convergence != nil && s.Sweep == nil {
		return nil, nil, errors.New("convergence needs a sweep over the resolution")
	}
	if err := s.validateStages(); err != nil {
		return nil, nil, err
	}
	return o, resolved, nil
}

// Expand lists the sweep values.
func (w *Sweep) Expand() ([]any, error) {
	if w.Param == "" {
		return nil, errors.New("sweep needs a param")
	}
	if len(w.Values) > 0 {
		if len(w.Values) > MaxRuns {
			return nil, fmt.Errorf("sweep: at most %d values", MaxRuns)
		}
		if err := sameUnits(w.Values); err != nil {
			return nil, fmt.Errorf("sweep: %w", err)
		}
		return w.Values, nil
	}
	if w.From == nil || w.To == nil || w.Steps < 2 || w.Steps > MaxRuns {
		return nil, fmt.Errorf("sweep needs values, or from, to and 2 to %d steps", MaxRuns)
	}
	from, to, unit, err := Bounds(w.From, w.To)
	if err != nil {
		return nil, fmt.Errorf("sweep: %w", err)
	}
	if w.Log && (from <= 0 || to <= 0) {
		return nil, errors.New("a logarithmic sweep needs positive bounds")
	}
	out := make([]any, w.Steps)
	for i := range out {
		t := float64(i) / float64(w.Steps-1)
		var v float64
		if w.Log {
			v = from * math.Pow(to/from, t)
		} else {
			v = from + (to-from)*t
		}
		v = Tidy(v)
		if unit == "" {
			out[i] = v
		} else {
			out[i] = strconv.FormatFloat(v, 'g', -1, 64) + " " + unit
		}
	}
	return out, nil
}

// Bounds reads two limits in the unit of the first one that has a unit.
func Bounds(from, to any) (a, b float64, unit string, err error) {
	a, unit, err = number(from)
	if err != nil {
		return 0, 0, "", fmt.Errorf("from: %w", err)
	}
	b, unit2, err := number(to)
	if err != nil {
		return 0, 0, "", fmt.Errorf("to: %w", err)
	}
	if err := sameUnits([]any{from, to}); err != nil {
		return 0, 0, "", err
	}
	if unit == "" {
		unit = unit2
	} else if unit2 != "" && unit2 != unit {
		if b, err = units.Convert(to, unit); err != nil {
			return 0, 0, "", fmt.Errorf("to: %w", err)
		}
	}
	return a, b, unit, nil
}

// sameUnits refuses a mix of bare numbers and quantities. A bare number is in
// the parameter's own unit, so 1 next to "5 mm" may mean 1 m. Zero is the same
// in every unit except those with an offset.
func sameUnits(values []any) error {
	var bare any
	unit := ""
	offset := false
	for _, v := range values {
		f, u, err := number(v)
		if err != nil {
			return nil // names, files: nothing to compare
		}
		if u == "" && (f != 0 || bare == nil) {
			bare = v
		}
		if u != "" {
			unit = u
			p, err := units.ParseUnit(u)
			if err != nil {
				return err
			}
			offset = offset || p.Offset != 0
		}
	}
	if bare == nil || unit == "" {
		return nil
	}
	if f, _, _ := number(bare); f == 0 && !offset {
		return nil
	}
	return fmt.Errorf("%v has no unit but another value is in %s; give every value a unit", bare, unit)
}

// Tidy rounds to 12 significant digits, which removes floating
// point noise such as 0.30000000000000004.
func Tidy(v float64) float64 {
	f, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	if err != nil {
		return v
	}
	return f
}

func number(v any) (float64, string, error) {
	switch x := v.(type) {
	case float64:
		return x, "", nil
	case int:
		return float64(x), "", nil
	case string:
		q, err := units.Split(x)
		return q.Value, q.Unit, err
	}
	return 0, "", fmt.Errorf("%v is not a number", v)
}

// Numeric returns a sweep value as a number in its own unit, for plotting.
func Numeric(v any) (float64, string, bool) {
	f, u, err := number(v)
	return f, u, err == nil
}

var segRe = regexp.MustCompile(`^([A-Za-z0-9_-]+)(?:\[([^\]]+)\])?(?:\.|$)`)

// splitPath breaks a parameter path into steps. A name in brackets may hold
// dots, as in "overrides[control.kp].value".
func splitPath(p string) ([]string, error) {
	var segs []string
	for rest := p; rest != "" || segs == nil; {
		m := segRe.FindStringSubmatch(rest)
		if m == nil || m[0] == rest && strings.HasSuffix(rest, ".") {
			return nil, fmt.Errorf("bad parameter path %q; write it like drive.frequency, loads[tip].force.0 or overrides[control.kp].value", p)
		}
		segs = append(segs, m[1])
		if m[2] != "" {
			segs = append(segs, m[2])
		}
		rest = rest[len(m[0]):]
	}
	return segs, nil
}

// itemNames lists what the items of a list can be called, for messages.
func itemNames(list []any) string {
	var names []string
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			for _, k := range []string{"ref", "name", "id"} {
				if n, ok := m[k].(string); ok && n != "" {
					names = append(names, n)
					break
				}
			}
		}
	}
	switch {
	case len(list) == 0:
		return "the list is empty; put the item in params first, with a nominal value"
	case len(names) == 0:
		return fmt.Sprintf("use an index from 0 to %d", len(list)-1)
	}
	return "it has " + strings.Join(names[:min(len(names), 12)], ", ")
}

// Set returns a deep copy of params with the value at path replaced. A path
// is dotted, and a list element is chosen by index or by its name, ref or id:
// "components[R1].value", "loads.0.force".
func Set(params map[string]any, p string, value any) (map[string]any, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		return nil, err
	}
	if root == nil {
		root = map[string]any{}
	}
	segs, err := splitPath(p)
	if err != nil {
		return nil, err
	}
	var cur any = root
	for i, seg := range segs {
		last := i == len(segs)-1
		switch node := cur.(type) {
		case map[string]any:
			if last {
				node[seg] = value
				return root, nil
			}
			if node[seg] == nil {
				node[seg] = map[string]any{}
			}
			cur = node[seg]
		case []any:
			idx := slices.IndexFunc(node, func(x any) bool {
				m, ok := x.(map[string]any)
				return ok && (m["ref"] == seg || m["name"] == seg || m["id"] == seg)
			})
			if idx < 0 {
				n, err := strconv.Atoi(seg)
				if err != nil || n < 0 || n >= len(node) {
					return nil, fmt.Errorf("parameter path %q: no item %q: %s", p, seg, itemNames(node))
				}
				idx = n
			}
			if last {
				node[idx] = value
				return root, nil
			}
			cur = node[idx]
		default:
			return nil, fmt.Errorf("parameter path %q does not exist", p)
		}
	}
	return root, nil
}
