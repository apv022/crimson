package actions

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Agents read results through tools that cut long answers, so they get a
// short form first: a few fields and one list of plain lines. The owner's
// interface and the CLI ask for the full record.

var fullField = schema.F("full", schema.Bool("Full record with provenance (the default for the owner; agents get a short summary)"))

// wantsFull reports whether the caller gets the complete result.
func wantsFull(c *Call) bool {
	if v, ok := c.Args["full"].(bool); ok {
		return v
	}
	return c.Actor.IsPerson()
}

// RunBrief is a run in a form that fits in an agent's tool result.
type RunBrief struct {
	Run    string `json:"run"`
	Status string `json:"status"`
	Check  string `json:"check,omitempty"`
	Title  string `json:"title"`
	Error  string `json:"error,omitempty"`
	// Summary holds metrics, checks, warnings, views and files as lines.
	Summary []string `json:"summary,omitempty"`
}

func (r *RunBrief) runID() string { return r.Run }

const briefLines = 60

func num(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }

// Brief summarizes a record.
func Brief(r *jobs.Record) *RunBrief {
	b := &RunBrief{Run: r.ID, Status: r.Status, Check: r.Check, Title: r.Title}
	if r.Error != nil {
		b.Error = r.Error.Message
	}
	add := func(format string, a ...any) { b.Summary = append(b.Summary, fmt.Sprintf(format, a...)) }
	for _, c := range r.Checks {
		add("check %s: %s, got %s, expected %s", c.Status, c.Name, c.Actual, c.Expected)
	}
	names := make([]string, 0, len(r.Metrics))
	for n := range r.Metrics {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		m := r.Metrics[n]
		if m.Text != "" {
			add("%s = %s", n, m.Text)
			continue
		}
		add("%s", strings.TrimSpace(n+" = "+num(float64(m.Value))+" "+m.Unit))
	}
	for _, w := range r.Warnings {
		add("warning: %s", w)
	}
	for _, d := range r.Diagnostics {
		where := d.File
		if d.Line > 0 {
			where += ":" + strconv.Itoa(d.Line)
		}
		add("%s", strings.TrimSpace(d.Severity+" "+where+": "+d.Message))
	}
	for _, v := range r.Views {
		add("view %d: %s (%s)", v.Index, v.Title, v.Type)
	}
	for _, a := range r.Artifacts {
		add("file %s (%d bytes)", a.Path, a.Bytes)
	}
	if n := len(r.Children); n > 0 {
		add("%d child runs; see runs or compare", n)
	}
	if len(b.Summary) > briefLines {
		b.Summary = append(b.Summary[:briefLines], "more: call get_run with full=true")
	}
	return b
}

// runResult shapes a run for its caller.
func runResult(c *Call, r *jobs.Record) any {
	if wantsFull(c) {
		return r
	}
	return Brief(r)
}

// briefParams writes an operation's parameters as one line each.
func briefParams(s *schema.Schema, prefix string, depth int, out []string) []string {
	if s == nil {
		return out
	}
	for _, name := range s.Names() {
		p := s.Properties[name]
		kind := p.Type
		if p.Unit != "" {
			kind += " in " + p.Unit
		}
		if len(p.Enum) > 0 {
			kind += ": " + strings.Join(p.Enum, "|")
		}
		if p.Format == schema.File || p.Format == schema.Dir {
			kind = "project " + p.Format + " path"
			if len(p.Extensions) > 0 {
				kind += " (" + strings.Join(p.Extensions, ", ") + ")"
			}
		}
		if slices.Contains(s.Required, name) {
			kind += ", required"
		} else if p.Default != nil {
			d := fmt.Sprint(p.Default)
			if len(d) > 40 {
				d = d[:37] + "..."
			}
			kind += ", default " + d
		}
		line := prefix + name + " (" + kind + ")"
		if t := p.Description; t != "" {
			line += ": " + t
		} else if p.Title != "" && !strings.EqualFold(p.Title, name) {
			line += ": " + p.Title
		}
		out = append(out, line)
		if depth > 0 {
			switch {
			case p.Type == schema.Object:
				out = briefParams(p, prefix+name+".", depth-1, out)
			case p.Type == schema.Array && p.Items != nil && p.Items.Type == schema.Object:
				out = briefParams(p.Items, prefix+name+"[].", depth-1, out)
			}
		}
	}
	return out
}

// briefCapability is one operation for an agent.
func briefCapability(c *Core, o op.Operation) map[string]any {
	s := o.Spec()
	var metrics []string
	for _, m := range s.Metrics {
		if m.Unit != "" {
			metrics = append(metrics, m.Name+" ("+m.Unit+")")
		} else {
			metrics = append(metrics, m.Name)
		}
	}
	out := map[string]any{"operation": s.ID, "title": s.Title, "summary": s.Summary, "metrics": strings.Join(metrics, ", "),
		"parameters": briefParams(s.Params, "", 2, nil)}
	if s.Risk != op.Safe {
		out["risk"] = s.Risk
	}
	if m := c.toolNeeds(s); len(m) > 0 {
		out["missing"] = strings.Join(m, "; ")
	}
	return out
}

// briefPlan is a validation result for an agent.
func briefPlan(p *jobs.Plan) map[string]any {
	var inputs []string
	for path := range p.Inputs {
		inputs = append(inputs, path)
	}
	slices.Sort(inputs)
	out := map[string]any{"ok": true, "operation": p.Operation.ID, "runs": p.Runs, "inputs": inputs}
	if len(p.Missing) > 0 {
		out["ok"], out["missing"] = false, strings.Join(p.Missing, "; ")
	}
	return out
}
