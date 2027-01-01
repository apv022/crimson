package report

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
)

// Options choose what goes into a report.
type Options struct {
	Title string
	Notes string   // the author's own text, shown first
	Runs  []string // empty: the newest successful run of each study, then other recent runs
	// Requirements are summarized at the top when given.
	Requirements []Requirement
	Generated    time.Time
}

// Requirement is one row of the requirements summary.
type Requirement struct {
	ID, Text, Metric, Status, Actual, Run string
}

const maxRuns = 30

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug makes a file name from a title.
func Slug(title string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if s == "" {
		s = "report"
	}
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	return s
}

// Write builds the report and saves reports/<slug>.md and .html, and the
// drawings that the Markdown shows in reports/<slug>-figures/.
func Write(p *project.Project, o Options) (mdPath, htmlPath string, err error) {
	d, page, err := build(p, o)
	if err != nil {
		return "", "", err
	}
	md := d.markdown()
	for _, f := range d.figures {
		if err := p.WriteBytes(path.Join("reports", f.name), f.data); err != nil {
			return "", "", err
		}
	}
	mdPath = path.Join("reports", Slug(o.Title)+".md")
	htmlPath = path.Join("reports", Slug(o.Title)+".html")
	if err := p.WriteBytes(mdPath, []byte(md)); err != nil {
		return "", "", err
	}
	return mdPath, htmlPath, p.WriteBytes(htmlPath, []byte(page))
}

func pick(p *project.Project, ids []string) ([]*jobs.Record, error) {
	if len(ids) == 0 {
		list, err := jobs.List(p, 0)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, s := range list {
			// The parts of a sweep or a chain are reported with the whole.
			if s.Status != jobs.Succeeded || s.Parent != "" {
				continue
			}
			key := s.Study
			if key == "" {
				key = s.Operation + "\x00" + s.Title
			}
			if !seen[key] && len(ids) < 12 {
				seen[key] = true
				ids = append(ids, s.ID)
			}
		}
		slices.Reverse(ids)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("there are no successful runs to report yet")
	}
	if len(ids) > maxRuns {
		return nil, fmt.Errorf("a report holds at most %d runs", maxRuns)
	}
	var out []*jobs.Record
	for _, id := range ids {
		r, err := jobs.ReadRecord(p, id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// cell makes text safe inside a Markdown table.
func cell(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", "\\", "\\\\").Replace(s)
	return strings.ReplaceAll(plain(s), "|", "\\|")
}

// plain keeps text from solvers and imported files from becoming HTML, links
// or pictures that load from elsewhere when a Markdown report is shown.
func plain(s string) string {
	return strings.NewReplacer("<", "&lt;", "](", "]\\(", "][", "]\\[").Replace(s)
}

func value(v any) string {
	switch x := v.(type) {
	case nil:
		return "–"
	case float64:
		return short(x)
	case string:
		return x
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		if len(b) > 160 {
			return string(b[:157]) + "…"
		}
		return string(b)
	}
}

type doc struct {
	md, html strings.Builder
	slug     string
	figures  []figure
	drawn    int // bytes of drawings in the page
}

// figure is a drawing kept as its own file, for the Markdown report.
type figure struct {
	name string // in the reports folder
	data []byte
}

// maxDrawn bounds the drawings of one page; it must open on a phone.
const maxDrawn = 6 << 20

func (d *doc) markdown() string { return strings.TrimLeft(d.md.String(), "\n") }

// figure adds a drawing: svg goes into the page, and data, when given, is the
// file for the Markdown instead of the svg.
func (d *doc) figure(title, svg, ext string, data []byte, caption string) {
	if svg == "" {
		return
	}
	d.heading(3, title)
	if d.drawn += len(svg); d.drawn > maxDrawn {
		d.para("Not drawn here, to keep the report small; open the run in Crimson.")
		return
	}
	if data == nil {
		data = []byte(svg)
	}
	if strings.HasPrefix(svg, "<svg") {
		name := fmt.Sprintf("%s-figures/%02d.%s", d.slug, len(d.figures)+1, ext)
		d.figures = append(d.figures, figure{name, data})
		alt := strings.Map(func(r rune) rune {
			if strings.ContainsRune("[]()<>!`\\\r\n", r) {
				return ' '
			}
			return r
		}, title)
		fmt.Fprintf(&d.md, "![%s](%s)\n\n", strings.Join(strings.Fields(alt), " "), name)
	}
	fmt.Fprintf(&d.html, "<figure>%s</figure>\n", svg)
	if caption != "" {
		d.para(caption)
	}
}

// picture wraps a PNG as a drawing for the page.
func picture(title string, png []byte, w, h int) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="100%%" role="img" aria-label="%s"><image width="%d" height="%d" href="data:image/png;base64,%s"/></svg>`,
		w, h, esc(title), w, h, base64.StdEncoding.EncodeToString(png))
}

func (d *doc) heading(level int, text string) {
	fmt.Fprintf(&d.md, "\n%s %s\n\n", strings.Repeat("#", level), cell(text))
	fmt.Fprintf(&d.html, "<h%d>%s</h%d>\n", level, esc(text), level)
}

func (d *doc) para(text string) { d.blocks(text, plain) }

// notes is para for the author's own text, which may hold links.
func (d *doc) notes(text string) {
	d.blocks(text, func(s string) string { return strings.ReplaceAll(s, "<", "&lt;") })
}

func (d *doc) blocks(text string, md func(string) string) {
	for _, block := range strings.Split(strings.TrimSpace(text), "\n\n") {
		fmt.Fprintf(&d.md, "%s\n\n", md(block))
		fmt.Fprintf(&d.html, "<p>%s</p>\n", strings.ReplaceAll(esc(block), "\n", "<br>"))
	}
}

func (d *doc) list(items []string) {
	d.html.WriteString("<ul>\n")
	for _, it := range items {
		fmt.Fprintf(&d.md, "- %s\n", cell(it))
		fmt.Fprintf(&d.html, "<li>%s</li>\n", esc(it))
	}
	d.md.WriteString("\n")
	d.html.WriteString("</ul>\n")
}

func (d *doc) table(head []string, rows [][]string) {
	d.html.WriteString("<table><thead><tr>")
	d.md.WriteString("|")
	for _, h := range head {
		fmt.Fprintf(&d.md, " %s |", cell(h))
		fmt.Fprintf(&d.html, "<th>%s</th>", esc(h))
	}
	d.md.WriteString("\n|" + strings.Repeat(" --- |", len(head)) + "\n")
	d.html.WriteString("</tr></thead><tbody>\n")
	for _, r := range rows {
		d.md.WriteString("|")
		d.html.WriteString("<tr>")
		for _, c := range r {
			fmt.Fprintf(&d.md, " %s |", cell(c))
			fmt.Fprintf(&d.html, "<td>%s</td>", esc(c))
		}
		d.md.WriteString("\n")
		d.html.WriteString("</tr>\n")
	}
	d.md.WriteString("\n")
	d.html.WriteString("</tbody></table>\n")
}

const style = `body{font:14px/1.5 system-ui,sans-serif;color:#1c1c1c;background:#fff;max-width:820px;margin:2rem auto;padding:0 1rem}
h1{font-size:1.6rem}h2{font-size:1.2rem;margin-top:2rem;border-top:1px solid #ddd;padding-top:1rem}h3{font-size:1rem}
table{border-collapse:collapse;width:100%;margin:.5rem 0 1rem;font-size:13px;display:block;overflow-x:auto}th,td{border:1px solid #ddd;padding:.25rem .5rem;text-align:left;vertical-align:top;overflow-wrap:break-word}
th{white-space:nowrap}td code{overflow-wrap:anywhere}
svg{max-width:100%;height:auto;border:1px solid #eee}code{font-size:12px}@media print{h2{break-before:auto}figure,table{break-inside:avoid}table{display:table}th{white-space:normal}}`

// Build returns the Markdown and the HTML of a report.
func Build(p *project.Project, o Options) (string, string, error) {
	d, page, err := build(p, o)
	if err != nil {
		return "", "", err
	}
	return d.markdown(), page, nil
}

func build(p *project.Project, o Options) (*doc, string, error) {
	if strings.TrimSpace(o.Title) == "" {
		o.Title = p.Name + " report"
	}
	if o.Generated.IsZero() {
		o.Generated = time.Now().UTC()
	}
	runs, err := pick(p, o.Runs)
	if err != nil {
		return nil, "", err
	}
	d := &doc{slug: Slug(o.Title)}
	d.heading(1, o.Title)
	d.para(fmt.Sprintf("Project %s. Generated %s by Crimson.", strings.Join(strings.Fields(p.Name), " "), o.Generated.UTC().Format("2006-01-02 15:04 UTC")))
	if o.Notes != "" {
		d.notes(o.Notes)
	}
	if len(o.Requirements) > 0 {
		d.heading(2, "Requirements")
		var rows [][]string
		for _, r := range o.Requirements {
			rows = append(rows, []string{r.ID, r.Text, r.Metric, r.Status, r.Actual, r.Run})
		}
		d.table([]string{"ID", "Requirement", "Metric", "Status", "Actual", "Run"}, rows)
	}
	listed := map[string]bool{}
	for _, r := range runs {
		listed[r.ID] = true
	}
	for _, r := range runs {
		var parts []*jobs.Record
		for _, id := range r.Children {
			if c, err := jobs.ReadRecord(p, id); err == nil {
				parts = append(parts, c)
			}
		}
		writeRun(d, p, r, parts)
		if r.Kind != "pipeline" {
			continue
		}
		// A chain is its stages; the whole only says how they are linked.
		for _, c := range parts {
			if !listed[c.ID] {
				listed[c.ID] = true
				writeRun(d, p, c, nil)
			}
		}
	}
	page := "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
		"<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; style-src 'unsafe-inline'; img-src data:\">" +
		"<title>" + esc(o.Title) + "</title><style>" + style + "</style></head><body>\n" + d.html.String() + "</body></html>\n"
	return d, page, nil
}

// columns is how many a table may have before it is turned on its side.
const columns = 9

func writeRun(d *doc, p *project.Project, r *jobs.Record, parts []*jobs.Record) {
	d.heading(2, r.Title)
	facts := [][]string{
		{"Run", r.ID},
		{"Operation", r.Operation},
		{"Status", r.Status},
		{"Started by", r.Actor.String()},
		{"Created", r.Created.UTC().Format("2006-01-02 15:04:05 UTC")},
	}
	if !r.Started.IsZero() && !r.Finished.IsZero() {
		facts = append(facts, []string{"Duration", fmt.Sprintf("%.3g s", r.Finished.Sub(r.Started).Seconds())})
	}
	if r.Study != "" {
		facts = append(facts, []string{"Study", r.Study})
	}
	if r.Sandbox != "" {
		facts = append(facts, []string{"Isolation", r.Sandbox})
	}
	for _, s := range r.Solvers {
		b, _ := json.Marshal(s)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		facts = append(facts, []string{"Solver", strings.TrimSpace(fmt.Sprintf("%v %v", m["name"], m["version"]))})
	}
	d.table([]string{"Field", "Value"}, facts)
	if r.Error != nil {
		d.para("Error: " + r.Error.Message)
	}

	// The verdict and the drawings first; a robot run has a hundred metrics.
	if len(r.Checks) > 0 {
		d.heading(3, "Checks")
		var rows [][]string
		for _, c := range r.Checks {
			// How far a value is from a one-sided limit is no error.
			off := c.Error
			if strings.HasPrefix(c.Expected, "<") || strings.HasPrefix(c.Expected, ">") {
				off = ""
			}
			rows = append(rows, []string{c.Name, strings.ToUpper(c.Status), c.Expected, c.Actual, off, c.Source})
		}
		d.table([]string{"Check", "Result", "Expected", "Actual", "Error", "Reference"}, rows)
	}
	if r.Kind != "pipeline" {
		partChecks(d, parts)
	}
	for _, ref := range r.Views {
		v, err := jobs.LoadView(p, r.ID, ref.Index, 300)
		if err != nil {
			continue
		}
		writeView(d, r, v)
	}
	if len(r.Metrics) > 0 && r.Kind != "pipeline" {
		d.heading(3, "Results")
		var names []string
		for n := range r.Metrics {
			names = append(names, n)
		}
		sort.Strings(names)
		var rows [][]string
		for _, n := range names {
			m := r.Metrics[n]
			v := m.Text
			if v == "" {
				v = short(float64(m.Value))
				if math.IsNaN(float64(m.Value)) {
					v = "–"
				}
			}
			rows = append(rows, []string{n, v, m.Unit, m.Description})
		}
		d.table([]string{"Metric", "Value", "Unit", "Meaning"}, rows)
	}
	if len(r.Params) > 0 {
		d.heading(3, "Parameters")
		values := r.Resolved
		if len(values) == 0 {
			values = r.Params
		}
		var names []string
		for n := range values {
			names = append(names, n)
		}
		sort.Strings(names)
		var rows [][]string
		for _, n := range names {
			given := ""
			if g, ok := r.Params[n]; ok {
				given = value(g)
			}
			rows = append(rows, []string{n, given, value(values[n])})
		}
		d.table([]string{"Parameter", "Given", "Used (SI units)"}, rows)
	}
	if len(r.Warnings) > 0 {
		d.heading(3, "Warnings")
		d.list(r.Warnings)
	}
	if len(r.Assumptions) > 0 {
		d.heading(3, "Assumptions and limits")
		d.list(r.Assumptions)
	}
	if len(r.Inputs) > 0 {
		d.heading(3, "Inputs")
		var rows [][]string
		for _, in := range r.Inputs {
			b, _ := json.Marshal(in)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			rows = append(rows, []string{value(m["path"]), value(m["sha256"])})
		}
		d.table([]string{"File", "SHA-256"}, rows)
	}
}

// partChecks lists the checks that each run of a sweep or search had.
func partChecks(d *doc, parts []*jobs.Record) {
	var rows [][]string
	for _, c := range parts {
		name := c.ID
		if c.Point != nil {
			name = value(c.Point.Value)
		}
		if c.Status != jobs.Succeeded {
			rows = append(rows, []string{name, "", strings.ToUpper(c.Status), "", "", ""})
		}
		for _, k := range c.Checks {
			rows = append(rows, []string{name, k.Name, strings.ToUpper(k.Status), k.Expected, k.Actual, k.Source})
		}
	}
	if len(rows) == 0 {
		return
	}
	d.heading(3, "Checks of each run")
	d.table([]string{"Value", "Check", "Result", "Expected", "Actual", "Reference"}, rows)
}

// onItsSide turns rows into columns.
func onItsSide(head []string, rows [][]string) ([]string, [][]string) {
	top := []string{head[0]}
	for _, r := range rows {
		top = append(top, r[0])
	}
	var out [][]string
	for j := 1; j < len(head); j++ {
		line := []string{head[j]}
		for _, r := range rows {
			line = append(line, r[j])
		}
		out = append(out, line)
	}
	return top, out
}

func writeView(d *doc, r *jobs.Record, v *op.View) {
	var svg string
	switch v.Type {
	case op.ViewPlot:
		if v.Plot != nil {
			svg = PlotSVG(v.Title, v.Plot)
		}
	case op.ViewField:
		if v.Field != nil {
			svg = FieldSVG(v.Title, v.Field)
		}
	case op.ViewMesh:
		if v.Mesh != nil {
			svg = MeshSVG(v.Title, v.Mesh)
		}
	case op.ViewAnim:
		if v.Anim != nil {
			svg = AnimSVG(v.Title, v.Anim)
		}
	case op.ViewTable:
		if v.Table == nil {
			return
		}
		d.heading(3, v.Title)
		head := make([]string, len(v.Table.Columns))
		for i, c := range v.Table.Columns {
			head[i] = c.Name
			if c.Unit != "" {
				head[i] += " [" + c.Unit + "]"
			}
		}
		var rows [][]string
		for i, row := range v.Table.Rows {
			if i == 100 {
				break
			}
			out := make([]string, len(head))
			for j, x := range row[:min(len(row), len(head))] {
				out[j] = value(x)
			}
			rows = append(rows, out)
		}
		if len(head) > columns && len(rows) < columns && len(rows) > 0 {
			head, rows = onItsSide(head, rows)
		}
		d.table(head, rows)
		if len(v.Table.Rows) > 100 {
			d.para(fmt.Sprintf("First 100 of %d rows; the rest is in run %s.", len(v.Table.Rows), r.ID))
		}
		return
	case op.ViewScene:
		if v.Scene == nil {
			return
		}
		last := Frames(v.Scene) - 1
		if png := SceneStill(v.Scene, last); png != nil {
			caption := "Blue lines show where the bodies went. Seen without perspective; the page in Crimson plays it back."
			if last > 0 {
				caption = fmt.Sprintf("The scene at %s s. ", short(v.Scene.Time[last])) + caption
			}
			d.figure(v.Title, picture(v.Title, png, stillW, stillH), "png", png, caption)
		} else {
			d.heading(3, v.Title)
		}
		writeView(d, r, &op.View{Type: op.ViewTable, Title: "Poses", Table: ScenePoses(v.Scene)})
		return
	case op.ViewText:
		if v.Text != "" {
			d.heading(3, v.Title)
			t := v.Text
			if len(t) > 4000 {
				t = t[:4000] + "…"
			}
			fmt.Fprintf(&d.md, "```\n%s\n```\n\n", strings.ReplaceAll(t, "```", "'''"))
			fmt.Fprintf(&d.html, "<pre>%s</pre>\n", esc(t))
		}
		return
	default:
		return
	}
	d.figure(v.Title, svg, "svg", nil, "")
}
