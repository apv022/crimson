package actions

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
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

// A robot run reports about a hundred metrics, which fit; views and files are
// cut earlier.
const (
	briefMetrics = 120
	briefOthers  = 24
)

func num(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }

// Brief summarizes a record. only, when given, picks metrics by name or
// pattern ("peak_*, tool_error_max").
func Brief(r *jobs.Record, only string) *RunBrief {
	b := &RunBrief{Run: r.ID, Status: r.Status, Check: r.Check, Title: r.Title}
	if r.Error != nil {
		b.Error = r.Error.Message
	}
	add := func(format string, a ...any) { b.Summary = append(b.Summary, fmt.Sprintf(format, a...)) }
	if !jobs.Terminal(r.Status) {
		add("%s", strings.TrimSpace(fmt.Sprintf("%.0f %% done. %s", 100*r.Progress, r.Message)))
	}
	for _, c := range r.Checks {
		add("check %s: %s, got %s, expected %s", c.Status, c.Name, c.Actual, c.Expected)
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
	names := make([]string, 0, len(r.Metrics))
	chain := r.Kind == "pipeline" && only == ""
	if chain && len(r.Metrics) > 0 {
		add("stages below; get_run of a stage's run has its %d metrics, or metrics=\"sim.peak_*\" here", len(r.Metrics))
	}
	for n := range r.Metrics {
		if !chain && matchesAny(only, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	for i, n := range names {
		if i == briefMetrics {
			add("%d more metrics; pick some with get_run metrics=\"%s*\"", len(names)-i, n[:min(len(n), 4)])
			break
		}
		add("%s", metricLine(n, r.Metrics[n]))
	}
	if only != "" {
		if len(names) == 0 && len(r.Children) == 0 {
			add("no metric matches %q", only)
		}
		return b
	}
	for i, v := range r.Views {
		if i == briefOthers {
			add("%d more views", len(r.Views)-i)
			break
		}
		add("view %d: %s (%s)", v.Index, v.Title, v.Type)
	}
	for i, a := range r.Artifacts {
		if i == briefOthers {
			add("%d more files", len(r.Artifacts)-i)
			break
		}
		add("file %s (%d bytes)", a.Path, a.Bytes)
	}
	// What the numbers rest on belongs in whatever is said about them.
	for i, a := range r.Assumptions {
		if i == 12 {
			add("%d more assumptions; get_run with full=true", len(r.Assumptions)-i)
			break
		}
		add("assumes: %s", a)
	}
	return b
}

func metricLine(name string, m op.Metric) string {
	if m.Text != "" {
		return name + " = " + m.Text
	}
	return strings.TrimSpace(name + " = " + num(float64(m.Value)) + " " + m.Unit)
}

// matchesAny reports whether name fits one of the comma separated patterns;
// no pattern fits everything.
func matchesAny(patterns, name string) bool {
	if strings.TrimSpace(patterns) == "" {
		return true
	}
	for _, p := range strings.Split(patterns, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if ok, _ := path.Match(p, name); ok || !strings.ContainsAny(p, "*?[") && strings.Contains(name, p) {
			return true
		}
	}
	return false
}

// briefParts adds a line for each run that a sweep, search or chain is made
// of, with the metrics that its checks look at (or those asked for).
func briefParts(b *RunBrief, p *project.Project, r *jobs.Record, only string) {
	told := false
	for i, id := range r.Children {
		if i == 60 {
			b.Summary = append(b.Summary, fmt.Sprintf("%d more runs", len(r.Children)-i))
			return
		}
		c, err := jobs.ReadRecord(p, id)
		if err != nil {
			continue
		}
		line := id
		if c.Point != nil {
			line = fmt.Sprintf("%v, run %s", c.Point.Value, id)
		}
		line += ": " + c.Status
		if c.Check != "" {
			line += ", check " + c.Check
		}
		if c.Error != nil {
			line += ", " + c.Error.Message
		}
		var names []string
		for n := range c.Metrics {
			if only != "" && matchesAny(only, n) || only == "" && slices.ContainsFunc(c.Checks, func(k checks.Outcome) bool { return k.Metric == n }) {
				names = append(names, n)
			}
		}
		slices.Sort(names)
		for _, n := range names[:min(len(names), 8)] {
			line += "; " + metricLine(n, c.Metrics[n])
		}
		b.Summary = append(b.Summary, line)
		told = told || len(names) > 0
	}
	if !told && jobs.Terminal(r.Status) {
		b.Summary = append(b.Summary, "no checks here say which metrics matter; get_run with metrics=\"name,other_*\" shows them for every run")
	}
}

// briefCompare is a comparison as one line per metric that differs, or that
// was asked for.
func briefCompare(full *Comparison, only string) map[string]any {
	var runs, lines []string
	for _, r := range full.Runs {
		l := r.ID + ": " + r.Title + ", " + r.Status
		if r.Check != "" {
			l += ", check " + r.Check
		}
		runs = append(runs, l)
	}
	same := 0
	for _, v := range full.Views {
		if v.Table == nil {
			continue
		}
		for _, row := range v.Table.Rows {
			// The last two columns are the largest change and its share in %.
			n := len(row)
			name, unit, values, diff, share := fmt.Sprint(row[0]), fmt.Sprint(row[1]), row[2:n-2], row[n-2], row[n-1]
			if only == "" && diff == jsonx.Float(0) {
				same++
				continue
			}
			if !matchesAny(only, name) {
				continue
			}
			var parts []string
			for _, x := range values {
				switch x := x.(type) {
				case jsonx.Float:
					parts = append(parts, num(float64(x)))
				case nil:
					parts = append(parts, "none")
				default:
					parts = append(parts, fmt.Sprint(x))
				}
			}
			line := label(name, unit) + ": " + strings.Join(parts, " | ")
			if d, ok := diff.(jsonx.Float); ok && d != 0 {
				line += " (" + num(float64(d))
				if r, ok := share.(jsonx.Float); ok {
					line += ", " + strconv.FormatFloat(float64(r), 'g', 3, 64) + " %"
				}
				line += ")"
			}
			lines = append(lines, line)
		}
	}
	out := map[string]any{"runs": runs, "metrics": lines, "note": "values in the order of runs; in brackets the largest change from the first run. full=true adds overlaid plots"}
	if same > 0 {
		out["same"] = same
	}
	return out
}

// runResult shapes a run for its caller.
func runResult(c *Call, r *jobs.Record) any {
	if wantsFull(c) {
		return r
	}
	only := str(c.Args, "metrics")
	b := Brief(r, only)
	if len(r.Children) > 0 {
		if p, err := openArg(c); err == nil {
			briefParts(b, p, r, only)
		}
	}
	return b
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
