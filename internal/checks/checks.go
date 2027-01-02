// Package checks evaluates pass/fail rules (requirements, reference values,
// tolerances) against the metrics of a run, with units.
package checks

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/units"
)

// Check is one rule.
type Check struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Text      string `json:"text,omitempty"`  // the requirement in words
	Study     string `json:"study,omitempty"` // for requirements files
	Metric    string `json:"metric"`
	Op        string `json:"op"` // <= >= < > == within between
	Value     any    `json:"value"`
	Tolerance string `json:"tolerance,omitempty"` // "2 %" of the value or "0.1 mm"
	Source    string `json:"source,omitempty"`    // where the value comes from
}

// Ops are the comparisons a check can make.
var Ops = []string{"<=", ">=", "<", ">", "==", "within", "between"}

// Outcome is the verdict on one check.
type Outcome struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Metric   string `json:"metric"`
	Status   string `json:"status"` // pass, fail, unknown
	Expected string `json:"expected"`
	Actual   string `json:"actual,omitempty"`
	Error    string `json:"error,omitempty"` // relative error against the value
	Detail   string `json:"detail,omitempty"`
	Source   string `json:"source,omitempty"`
}

// Statuses.
const (
	Pass    = "pass"
	Fail    = "fail"
	Unknown = "unknown"
)

// Validate checks the rule itself, without metrics.
func (c Check) Validate() error {
	if c.Metric == "" {
		return fmt.Errorf("check %q needs a metric", c.label())
	}
	if !slices.Contains(Ops, c.Op) {
		return fmt.Errorf("check %q: unknown op %q; it is one of %s", c.label(), c.Op, strings.Join(Ops, ", "))
	}
	if c.Op == "between" {
		if l, ok := c.Value.([]any); !ok || len(l) != 2 {
			return fmt.Errorf("check %q: between needs [low, high]", c.label())
		}
	} else if c.Value == nil {
		return fmt.Errorf("check %q needs a value", c.label())
	}
	return nil
}

func (c Check) label() string {
	for _, s := range []string{c.Name, c.ID, c.Metric} {
		if s != "" {
			return s
		}
	}
	return "check"
}

// Evaluate applies c to the metrics of a run.
func Evaluate(c Check, metrics map[string]op.Metric) Outcome {
	o := Outcome{ID: c.ID, Name: c.label(), Metric: c.Metric, Status: Unknown, Source: c.Source}
	o.Expected = c.Op + " " + display(c.Value)
	if c.Tolerance != "" {
		o.Expected += " ± " + c.Tolerance
	}
	if err := c.Validate(); err != nil {
		o.Detail = err.Error()
		return o
	}
	m, ok := metrics[c.Metric]
	if !ok {
		o.Detail = "the run reported no metric called " + c.Metric
		return o
	}
	v := float64(m.Value)
	if m.Text != "" && math.IsNaN(v) || m.Text != "" && c.Op == "==" {
		o.Actual = m.Text
		if s, ok := c.Value.(string); ok {
			o.Status = verdict(strings.EqualFold(strings.TrimSpace(s), strings.TrimSpace(m.Text)))
		}
		return o
	}
	o.Actual = units.Format(v, m.Unit)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		o.Detail = "the metric is not a finite number"
		return o
	}
	get := func(x any) (float64, error) { return units.Convert(x, m.Unit) }
	if c.Op == "between" {
		l := c.Value.([]any)
		lo, err1 := get(l[0])
		hi, err2 := get(l[1])
		if err1 != nil || err2 != nil {
			o.Detail = first(err1, err2).Error()
			return o
		}
		o.Status = verdict(v >= lo && v <= hi)
		return o
	}
	want, err := get(c.Value)
	if err != nil {
		o.Detail = err.Error()
		return o
	}
	if want != 0 {
		o.Error = strconv.FormatFloat(100*math.Abs(v-want)/math.Abs(want), 'g', 3, 64) + " %"
	}
	tol, err := tolerance(c.Tolerance, want, m.Unit)
	if err != nil {
		o.Detail = err.Error()
		return o
	}
	switch c.Op {
	case "<=":
		o.Status = verdict(v <= want+tol)
	case ">=":
		o.Status = verdict(v >= want-tol)
	case "<":
		o.Status = verdict(v < want+tol)
	case ">":
		o.Status = verdict(v > want-tol)
	case "==", "within":
		if c.Tolerance == "" {
			tol = 0.01 * math.Abs(want)
			o.Expected += " ± 1 %"
		}
		o.Status = verdict(math.Abs(v-want) <= tol)
	}
	return o
}

func tolerance(s string, want float64, unit string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if p, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || f < 0 {
			return 0, fmt.Errorf("bad tolerance %q", s)
		}
		return math.Abs(want) * f / 100, nil
	}
	q, err := units.Split(s)
	if err != nil {
		return 0, err
	}
	if q.Unit == "" {
		return math.Abs(q.Value), nil
	}
	// A tolerance is a difference, so offsets (degC) do not apply.
	from, err := units.ParseUnit(q.Unit)
	if err != nil {
		return 0, err
	}
	to, err := units.ParseUnit(unit)
	if err != nil {
		return 0, err
	}
	if !from.Compatible(to) {
		return 0, fmt.Errorf("tolerance %q does not match %q", s, unit)
	}
	return math.Abs(q.Value * from.Factor / to.Factor), nil
}

func display(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, p := range x {
			parts[i] = display(p)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return "?"
		}
		return string(b)
	}
}

func verdict(ok bool) string {
	if ok {
		return Pass
	}
	return Fail
}

func first(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// Worst summarizes many outcomes: fail beats unknown beats pass; "" if none.
func Worst(list []Outcome) string {
	out := ""
	for _, o := range list {
		switch {
		case o.Status == Fail:
			return Fail
		case o.Status == Unknown:
			out = Unknown
		case out == "":
			out = Pass
		}
	}
	return out
}
