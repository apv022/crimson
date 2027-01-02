package actions

// Reading a result in small pieces. A robot run holds megabytes of plots and
// poses; whoever reads it through a tool, or on a phone, wants a few channels
// at a few times.

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/report"
	"github.com/apv022/crimson/internal/schema"
)

const maxChannels = 24

// channel is one curve of a run.
type channel struct {
	group, name, unit string
	xlabel, xunit     string
	x, y              []float64
}

func (c *channel) full() string {
	if c.group == "" {
		return c.name
	}
	return c.group + "/" + c.name
}

// match says how well a pattern names the channel: 3 its full name, 2 its own
// name, 1 a part of it, 0 not at all. Stars match anything.
func (c *channel) match(pattern string) int {
	p, full, name := strings.ToLower(pattern), strings.ToLower(c.full()), strings.ToLower(c.name)
	if strings.Contains(p, "*") {
		// A slash is an ordinary character here.
		flat := func(s string) string { return strings.ReplaceAll(s, "/", "\x01") }
		p = strings.NewReplacer(`\`, `\\`, "[", `\[`, "?", `\?`).Replace(flat(p))
		for _, s := range []string{full, name} {
			if ok, _ := path.Match(p, flat(s)); ok {
				return 3
			}
		}
		return 0
	}
	switch {
	case p == full:
		return 3
	case p == name:
		return 2
	case strings.Contains(full, p):
		return 1
	}
	return 0
}

func rangeOf(c *channel) (lo, hi float64, iLo, iHi int) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for i, v := range c.y {
		if v < lo {
			lo, iLo = v, i
		}
		if v > hi {
			hi, iHi = v, i
		}
	}
	return
}

// line describes a channel in one line.
func (c *channel) line() string {
	s := c.full()
	if c.unit != "" {
		s += " [" + c.unit + "]"
	}
	if len(c.y) == 0 {
		return s + ": empty"
	}
	lo, hi, iLo, iHi := rangeOf(c)
	if math.IsInf(lo, 0) {
		return fmt.Sprintf("%s: %d points, none finite", s, len(c.y))
	}
	if lo == hi {
		return fmt.Sprintf("%s: %d points, always %s", s, len(c.y), num(lo))
	}
	at := func(i int) string { return strings.TrimSpace(num(c.x[i]) + " " + c.xunit) }
	return fmt.Sprintf("%s: %d points, min %s at %s, max %s at %s, last %s", s, len(c.y), num(lo), at(iLo), num(hi), at(iHi), num(c.y[len(c.y)-1]))
}

// liveChannels are the samples a run has reported so far.
func liveChannels(p *project.Project, id string) ([]*channel, error) {
	samples, _, err := jobs.Telemetry(p, id, 0, 0)
	if err != nil {
		return nil, err
	}
	by := map[string]*channel{}
	var out []*channel
	for _, raw := range samples {
		var s struct {
			T float64            `json:"t"`
			V map[string]float64 `json:"v"`
		}
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		for name, v := range s.V {
			c := by[name]
			if c == nil {
				c = &channel{name: name, xlabel: "Time", xunit: "s"}
				by[name] = c
				out = append(out, c)
			}
			c.x, c.y = append(c.x, s.T), append(c.y, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// resultChannels are the curves of a finished run's plots, and the ways of the
// bodies in its 3-D scene.
func resultChannels(p *project.Project, r *jobs.Record) []*channel {
	var out []*channel
	for _, ref := range r.Views {
		if ref.Type != op.ViewPlot && ref.Type != op.ViewScene {
			continue
		}
		v, err := jobs.LoadView(p, r.ID, ref.Index, 0)
		if err != nil {
			continue
		}
		if v.Plot != nil {
			for _, s := range v.Plot.Series {
				unit := s.Unit
				if unit == "" && s.Axis == "y2" && v.Plot.Y2 != nil {
					unit = v.Plot.Y2.Unit
				}
				if unit == "" {
					unit = v.Plot.Y.Unit
				}
				n := min(len(s.X), len(s.Y))
				out = append(out, &channel{group: v.Title, name: s.Name, unit: unit, xlabel: v.Plot.X.Label, xunit: v.Plot.X.Unit, x: s.X[:n], y: s.Y[:n]})
			}
		}
		if v.Scene != nil {
			for _, b := range v.Scene.Bodies {
				n := len(b.Pos) / 3
				if n < 2 || n != len(v.Scene.Time) || still(b.Pos) {
					continue // the scene's summary has its place
				}
				for axis, letter := range []string{"x", "y", "z"} {
					y := make([]float64, n)
					for i := range n {
						y[i] = b.Pos[3*i+axis]
					}
					out = append(out, &channel{group: v.Title, name: b.Name + "." + letter, unit: "m", xlabel: "Time", xunit: "s", x: v.Scene.Time, y: y})
				}
			}
		}
	}
	return out
}

func still(pos []float64) bool {
	for i := 3; i < len(pos); i++ {
		if pos[i] != pos[i%3] {
			return false
		}
	}
	return true
}

// Samples is the answer of the samples action.
type Samples struct {
	Run    string `json:"run"`
	Status string `json:"status"`
	Source string `json:"source"`
	// Channels describes each channel in one line, with its extremes, which
	// hold for the whole range asked for and not only for the rows.
	Channels []string `json:"channels"`
	Columns  []string `json:"columns,omitempty"`
	Rows     [][]cell `json:"rows,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// cell is a number with six digits; null where there is none.
type cell float64

func (c cell) MarshalJSON() ([]byte, error) {
	f := float64(c)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(f, 'g', 6, 64)), nil
}

func ascending(x []float64) bool {
	for i := 1; i < len(x); i++ {
		if !(x[i] >= x[i-1]) {
			return false
		}
	}
	return true
}

// readSamples picks channels and thins them to rows.
func readSamples(p *project.Project, r *jobs.Record, want string, points int, from, to *float64) (*Samples, error) {
	out := &Samples{Run: r.ID, Status: r.Status, Source: "result", Channels: []string{}}
	var all []*channel
	if jobs.Terminal(r.Status) {
		all = resultChannels(p, r)
	}
	if len(all) == 0 {
		var err error
		if all, err = liveChannels(p, r.ID); err != nil {
			return nil, err
		}
		out.Source = "live"
	}
	if len(all) == 0 {
		switch {
		case len(r.Children) > 0:
			return nil, Errorf("not_found", "run %s is made of other runs; ask for one of them: %s", r.ID, strings.Join(r.Children, ", "))
		case !jobs.Terminal(r.Status):
			out.Note = "nothing reported yet; ask again"
			return out, nil
		}
		return nil, Errorf("not_found", "run %s (%s) has no curves; see its views and files with get_run", r.ID, r.Status)
	}
	if strings.TrimSpace(want) == "" {
		for _, c := range all {
			out.Channels = append(out.Channels, c.line())
		}
		out.Note = `name channels to read them, such as channels="` + all[0].name + `" or "*current*"`
		return out, nil
	}
	var picked []*channel
	for _, pattern := range strings.Split(want, ",") {
		if pattern = strings.TrimSpace(pattern); pattern == "" {
			continue
		}
		best := 1
		for _, c := range all {
			best = max(best, c.match(pattern))
		}
		found := false
		for _, c := range all {
			if c.match(pattern) == best {
				found = true
				if !slices.Contains(picked, c) {
					picked = append(picked, c)
				}
			}
		}
		if !found {
			var groups []string
			for _, c := range all {
				if !slices.Contains(groups, c.group) && c.group != "" {
					groups = append(groups, c.group)
				}
			}
			if groups == nil {
				for _, c := range all {
					groups = append(groups, c.name)
				}
			}
			return nil, Errorf("not_found", "no channel matches %q; ask without channels for all %d. There are: %s", pattern, len(all), strings.Join(groups, ", "))
		}
	}
	if len(picked) > maxChannels {
		return nil, Errorf("bad_request", "%q names %d channels and %d fit in one answer; be more exact, for example %q", want, len(picked), maxChannels, picked[0].full())
	}
	if len(picked) == 0 {
		return nil, Errorf("bad_request", "name at least one channel")
	}
	// Curves share rows when they share an axis.
	first := picked[0]
	for _, c := range picked {
		if c.xlabel != first.xlabel || c.xunit != first.xunit || len(picked) > 1 && !ascending(c.x) {
			return nil, Errorf("bad_request", "%q and %q have different x axes; ask for them one at a time", first.full(), c.full())
		}
	}
	inOrder := ascending(first.x)
	if (from != nil || to != nil) && !inOrder {
		return nil, Errorf("bad_request", "%q is not a function of its x axis, so it has no range", first.full())
	}
	lo, hi := math.Inf(-1), math.Inf(1)
	if from != nil {
		lo = *from
	}
	if to != nil {
		hi = *to
	}
	longest := 0
	for i, c := range picked {
		cut := &channel{group: c.group, name: c.name, unit: c.unit, xlabel: c.xlabel, xunit: c.xunit, x: c.x, y: c.y}
		if inOrder {
			a := sort.SearchFloat64s(c.x, lo)
			b := sort.Search(len(c.x), func(i int) bool { return c.x[i] > hi })
			b = max(a, b)
			cut.x, cut.y = c.x[a:b], c.y[a:b]
		}
		picked[i] = cut
		if len(cut.x) > len(picked[longest].x) {
			longest = i
		}
		out.Channels = append(out.Channels, cut.line())
	}
	base := picked[longest]
	if len(base.x) == 0 {
		return nil, Errorf("bad_request", "there are no samples in that range; %s", strings.TrimSpace("the curve runs from "+num(first.x[0])+" to "+num(first.x[len(first.x)-1])+" "+first.xunit))
	}
	out.Columns = []string{label(strings.ToLower(first.xlabel), first.xunit)}
	sameNames := map[string]int{}
	for _, c := range picked {
		sameNames[c.name]++
	}
	for _, c := range picked {
		n := c.name
		if sameNames[n] > 1 {
			n = c.full()
		}
		out.Columns = append(out.Columns, label(n, c.unit))
	}
	n := min(points, len(base.x))
	last := -1
	for k := range n {
		i := 0
		if n > 1 {
			i = int(math.Round(float64(k) * float64(len(base.x)-1) / float64(n-1)))
		}
		if i == last {
			continue
		}
		last = i
		row := []cell{cell(base.x[i])}
		for _, c := range picked {
			row = append(row, cell(nearest(c, base.x[i], i)))
		}
		out.Rows = append(out.Rows, row)
	}
	if len(base.x) > n {
		out.Note = fmt.Sprintf("%d of %d samples, evenly spaced; the extremes above are of all of them", len(out.Rows), len(base.x))
	}
	return out, nil
}

// nearest is a channel's sample closest to x; i is a good guess of its index.
func nearest(c *channel, x float64, i int) float64 {
	if i < len(c.x) && c.x[i] == x {
		return c.y[i]
	}
	if len(c.x) == 0 {
		return math.NaN()
	}
	j := sort.SearchFloat64s(c.x, x)
	if j == len(c.x) || j > 0 && x-c.x[j-1] <= c.x[j]-x {
		j--
	}
	return c.y[j]
}

// briefView describes a view that has no small form of its own numbers.
func briefView(v *op.View) any {
	out := map[string]any{"type": v.Type, "title": v.Title}
	switch {
	case v.Scene != nil:
		s := v.Scene
		out["frames"] = report.Frames(s)
		if n := len(s.Time); n > 1 {
			out["time"] = fmt.Sprintf("%s to %s s", num(s.Time[0]), num(s.Time[n-1]))
		}
		t := report.ScenePoses(s)
		var lines []string
		for _, row := range t.Rows {
			var parts []string
			for i, c := range row[1:] {
				parts = append(parts, fmt.Sprintf("%s %v", label(t.Columns[i+1].Name, t.Columns[i+1].Unit), c))
			}
			lines = append(lines, fmt.Sprintf("%v: %s", row[0], strings.Join(parts, "; ")))
		}
		out["bodies"] = lines
		var joints []string
		for _, j := range s.Joints {
			l := fmt.Sprintf("%s (%s) moves %s", j.Name, j.Type, j.Body)
			if len(j.Range) == 2 {
				l += fmt.Sprintf(", range %s to %s", num(j.Range[0]), num(j.Range[1]))
			}
			if len(j.Q) > 0 {
				l += fmt.Sprintf(", ends at %s", num(j.Q[len(j.Q)-1]))
			}
			joints = append(joints, l)
		}
		out["joints"] = joints
		if c := s.Contacts; c != nil && len(c.Points) > 0 {
			peak := 0.0
			for i := 0; i+5 < len(c.Points); i += 6 {
				f := c.Points[i+3 : i+6]
				peak = math.Max(peak, math.Sqrt(f[0]*f[0]+f[1]*f[1]+f[2]*f[2]))
			}
			out["contacts"] = fmt.Sprintf("%d contact points over all frames, largest force %s N", len(c.Points)/6, num(peak))
		}
		out["note"] = "samples reads the way of a body, such as channels=\"" + firstBody(s) + ".z\"; full=true gives every frame and shape"
	case v.Mesh != nil:
		m := v.Mesh
		out["triangles"], out["unit"] = len(m.Triangles)/3, m.Unit
		var fields []string
		for _, s := range m.Scalars {
			c := channel{name: s.Name, unit: s.Unit, y: s.Values}
			lo, hi, _, _ := rangeOf(&c)
			fields = append(fields, fmt.Sprintf("%s: %s to %s", label(s.Name, s.Unit), num(lo), num(hi)))
		}
		out["fields"] = fields
		out["note"] = "full=true gives every vertex"
	case v.Field != nil:
		f := v.Field
		c := channel{y: f.Values}
		lo, hi, _, _ := rangeOf(&c)
		out["grid"] = fmt.Sprintf("%d by %d from (%s, %s) in steps of %s and %s %s", f.Nx, f.Ny, num(f.X0), num(f.Y0), num(f.Dx), num(f.Dy), f.XUnit)
		out["values"] = fmt.Sprintf("%s: %s to %s", label(f.Name, f.Unit), num(lo), num(hi))
		out["note"] = "full=true gives every value"
	case v.Anim != nil:
		var shapes []string
		for _, s := range v.Anim.Shapes {
			shapes = append(shapes, s.Name+" ("+s.Kind+")")
		}
		out["frames"], out["shapes"] = len(v.Anim.Time), shapes
		out["note"] = "full=true gives every frame"
	default:
		return v
	}
	return out
}

func firstBody(s *op.Scene) string {
	for _, b := range s.Bodies {
		if len(b.Pos) > 3 {
			return b.Name
		}
	}
	return "body"
}

func init() {
	register(&Action{Name: "samples", Summary: "Read chosen curves of a run as a small table: joint angles, currents, sensors, body positions. Without channels: what there is, with extremes. While the run is going: its live telemetry.",
		Returns: "{channels, columns, rows}", Quiet: true,
		Params: schema.Obj(projectParam, runParam,
			schema.F("channels", schema.Str("Channels").Doc(`Names separated by commas; a part of a name will do and * matches anything: "elbow", "Motor currents/*", "payload.z"`)),
			schema.F("points", schema.Int("Rows").With(40).Range(1, 2000)),
			schema.F("from", schema.Num("From").Doc("Start of the range, in the unit of the x axis (time in s)")),
			schema.F("to", schema.Num("To").Doc("End of the range"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			r, err := c.Core.Jobs.Get(p, str(c.Args, "run"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			limit := func(name string) *float64 {
				if v, ok := c.Args[name].(float64); ok {
					return &v
				}
				return nil
			}
			return readSamples(p, r, str(c.Args, "channels"), int(c.Args["points"].(float64)), limit("from"), limit("to"))
		}})
}
