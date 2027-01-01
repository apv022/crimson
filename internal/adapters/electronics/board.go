package electronics

import (
	"context"
	"fmt"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Board is what Crimson understands of a .kicad_pcb file. Lengths are in mm
// with y downwards, as in the file.
type Board struct {
	Version, Generator, Title, Rev string
	Thickness                      float64
	Layers                         []Layer
	Nets                           []string
	Footprints                     []Footprint
	Tracks                         []Track
	Vias                           []Via
	Zones                          []Zone
	Loops                          [][]point // closed outlines, largest first
	Open                           []point   // loose ends of an outline that does not close
	Area                           float64   // mm^2, cutouts removed
	Min, Max                       point     // of the outline
	HasOutline                     bool
}

type Layer struct{ Name, Kind, User string }

type Footprint struct {
	Ref, Value, Lib, Side, Attr string
	At                          point
	Angle                       float64
	Pads                        []Pad
	line                        int
}

type Pad struct {
	Number, Kind, Shape, Net string
	At                       point // absolute
	Angle, W, H, Drill       float64
	Layers                   []string
}

type Track struct {
	Points        []point
	Width, Length float64
	Layer, Net    string
}

type Via struct {
	At          point
	Size, Drill float64
	Net         string
}

type Zone struct {
	Net     string
	Layers  []string
	Outline [][]point
	Keepout bool
}

func (b *Board) copper() []string {
	var out []string
	for _, l := range b.Layers {
		if strings.HasSuffix(l.Name, ".Cu") {
			out = append(out, l.Name)
		}
	}
	return out
}

func parseBoard(data []byte) (*Board, error) {
	root, err := openKiCad(data, "kicad_pcb")
	if err != nil {
		return nil, err
	}
	b := &Board{Version: root.get("version").str(1), Generator: root.get("generator").str(1), Thickness: root.get("general").get("thickness").num(1)}
	if tb := root.get("title_block"); tb != nil {
		b.Title, b.Rev = tb.get("title").str(1), tb.get("rev").str(1)
	}
	if l := root.get("layers"); l != nil {
		for _, k := range l.kids[1:] {
			if k.list {
				b.Layers = append(b.Layers, Layer{k.str(1), k.str(2), k.str(3)})
			}
		}
	}
	numbered := map[string]string{}
	nets := map[string]bool{}
	for _, n := range root.all("net") {
		numbered[n.str(1)] = n.str(2)
		if n.str(2) != "" {
			nets[n.str(2)] = true
		}
	}
	// KiCad 9 and older write (net 3 "GND") or (net 3); newer files may
	// write only the name.
	netOf := func(n *sexpr) string {
		k := n.get("net")
		if k == nil || len(k.kids) < 2 {
			return ""
		}
		name := k.str(2)
		if name == "" {
			name = k.str(1)
			if !k.kids[1].quoted {
				if v, ok := numbered[name]; ok {
					name = v
				} else if _, err := strconv.Atoi(name); err == nil {
					name = ""
				}
			}
		}
		if name != "" {
			nets[name] = true
		}
		return name
	}
	var edges [][]point
	for _, k := range root.kids {
		switch k.name() {
		case "footprint", "module":
			f, e := readFootprint(k, netOf)
			b.Footprints = append(b.Footprints, f)
			edges = append(edges, e...)
		case "segment", "arc":
			pts, length := []point{k.get("start").point(), k.get("end").point()}, 0.0
			if m := k.get("mid"); m != nil {
				pts, length = arcThrough(pts[0], m.point(), pts[1])
			} else {
				length = dist(pts[0], pts[1])
			}
			b.Tracks = append(b.Tracks, Track{pts, k.get("width").num(1), length, k.get("layer").str(1), netOf(k)})
		case "via":
			b.Vias = append(b.Vias, Via{k.get("at").point(), k.get("size").num(1), k.get("drill").num(1), netOf(k)})
		case "zone":
			z := Zone{Net: k.get("net_name").str(1), Keepout: k.get("keepout") != nil}
			if z.Net == "" {
				z.Net = netOf(k)
			}
			for _, name := range []string{"layer", "layers"} {
				if l := k.get(name); l != nil {
					for _, a := range l.kids[1:] {
						z.Layers = append(z.Layers, a.atom)
					}
				}
			}
			for _, p := range k.all("polygon") {
				z.Outline = append(z.Outline, readPoints(p.get("pts")))
			}
			b.Zones = append(b.Zones, z)
		default:
			if kind, ok := strings.CutPrefix(k.name(), "gr_"); ok && k.get("layer").str(1) == "Edge.Cuts" {
				if p := readShape(kind, k); len(p) > 1 {
					edges = append(edges, p)
				}
			}
		}
	}
	for n := range nets {
		b.Nets = append(b.Nets, n)
	}
	sort.Strings(b.Nets)
	if len(edges) > 50_000 {
		return nil, fmt.Errorf("the outline has %d pieces, more than Crimson joins", len(edges))
	}
	b.outline(edges)
	return b, nil
}

func readFootprint(n *sexpr, netOf func(*sexpr) string) (Footprint, [][]point) {
	at := n.get("at")
	f := Footprint{Lib: n.str(1), Side: "front", At: at.point(), Angle: at.num(3), line: n.line,
		Ref: n.property("Reference"), Value: n.property("Value")}
	if n.get("layer").str(1) == "B.Cu" {
		f.Side = "back"
	}
	for _, t := range n.all("fp_text") {
		switch t.str(1) {
		case "reference":
			f.Ref = t.str(2)
		case "value":
			f.Value = t.str(2)
		}
	}
	if a := n.get("attr"); a != nil {
		for _, k := range a.kids[1:] {
			if k.atom == "smd" || k.atom == "through_hole" {
				f.Attr = k.atom
			}
		}
	}
	sin, cos := math.Sincos(f.Angle * math.Pi / 180)
	place := func(p point) point {
		return point{f.At.x + p.x*cos + p.y*sin, f.At.y - p.x*sin + p.y*cos}
	}
	for _, p := range n.all("pad") {
		pa := p.get("at")
		size, drill := p.get("size"), p.get("drill")
		pad := Pad{Number: p.str(1), Kind: p.str(2), Shape: p.str(3), At: place(pa.point()), Angle: pa.num(3), W: size.num(1), H: size.num(2), Net: netOf(p)}
		if drill != nil {
			pad.Drill = drill.num(1)
			if drill.str(1) == "oval" {
				pad.Drill = math.Min(drill.num(2), drill.num(3))
				if len(drill.kids) < 4 || drill.kids[3].list {
					pad.Drill = drill.num(2)
				}
			}
		}
		if l := p.get("layers"); l != nil {
			for _, a := range l.kids[1:] {
				pad.Layers = append(pad.Layers, a.atom)
			}
		}
		f.Pads = append(f.Pads, pad)
	}
	var edges [][]point
	for _, k := range n.kids {
		if kind, ok := strings.CutPrefix(k.name(), "fp_"); ok && k.get("layer").str(1) == "Edge.Cuts" {
			if p := readShape(kind, k); len(p) > 1 {
				for i := range p {
					p[i] = place(p[i])
				}
				edges = append(edges, p)
			}
		}
	}
	return f, edges
}

// readShape flattens a graphic item into a polyline.
func readShape(kind string, n *sexpr) []point {
	a, e := n.get("start").point(), n.get("end").point()
	switch kind {
	case "line":
		return []point{a, e}
	case "rect":
		return []point{a, {e.x, a.y}, e, {a.x, e.y}, a}
	case "arc":
		if m := n.get("mid"); m != nil {
			p, _ := arcThrough(a, m.point(), e)
			return p
		}
		// KiCad 5: start is the centre, end the first point, angle clockwise.
		return sweepArc(a, e, n.get("angle").num(1)*math.Pi/180)
	case "circle":
		c := n.get("center").point()
		p := sweepArc(c, e, 2*math.Pi)
		p[len(p)-1] = p[0]
		return p
	case "poly":
		p := readPoints(n.get("pts"))
		if len(p) > 2 && p[0] != p[len(p)-1] {
			p = append(p, p[0])
		}
		return p
	case "curve":
		p := readPoints(n.get("pts"))
		if len(p) != 4 {
			return nil
		}
		out := make([]point, 0, 65)
		for i := range 65 {
			t := float64(i) / 64
			s := 1 - t
			w := [4]float64{s * s * s, 3 * s * s * t, 3 * s * t * t, t * t * t}
			var q point
			for k, v := range w {
				q.x += v * p[k].x
				q.y += v * p[k].y
			}
			out = append(out, q)
		}
		return out
	}
	return nil
}

func readPoints(n *sexpr) []point {
	var out []point
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		switch k.name() {
		case "xy":
			out = append(out, k.point())
		case "arc":
			p, _ := arcThrough(k.get("start").point(), k.get("mid").point(), k.get("end").point())
			out = append(out, p...)
		}
	}
	return out
}

func dist(a, b point) float64 { return math.Hypot(a.x-b.x, a.y-b.y) }

// sweepArc turns p around c by angle (clockwise on screen, y down).
func sweepArc(c, p point, angle float64) []point {
	n := max(2, int(math.Ceil(math.Abs(angle)/(2*math.Pi)*360)))
	n = min(n, 720)
	r, a0 := dist(c, p), math.Atan2(p.y-c.y, p.x-c.x)
	out := make([]point, n+1)
	for i := range out {
		s, k := math.Sincos(a0 + angle*float64(i)/float64(n))
		out[i] = point{c.x + r*k, c.y + r*s}
	}
	return out
}

// arcThrough flattens the arc a-m-b and returns its true length.
func arcThrough(a, m, b point) ([]point, float64) {
	d := 2 * (a.x*(m.y-b.y) + m.x*(b.y-a.y) + b.x*(a.y-m.y))
	chord := dist(a, m) + dist(m, b)
	if math.Abs(d) < 1e-9*chord*chord || chord == 0 {
		return []point{a, m, b}, chord
	}
	sq := func(p point) float64 { return p.x*p.x + p.y*p.y }
	c := point{(sq(a)*(m.y-b.y) + sq(m)*(b.y-a.y) + sq(b)*(a.y-m.y)) / d, (sq(a)*(b.x-m.x) + sq(m)*(a.x-b.x) + sq(b)*(m.x-a.x)) / d}
	angle := func(p point) float64 { return math.Atan2(p.y-c.y, p.x-c.x) }
	turn := func(x float64) float64 { return math.Mod(x+4*math.Pi, 2*math.Pi) }
	sweep := turn(angle(b) - angle(a))
	if turn(angle(m)-angle(a)) > sweep {
		sweep -= 2 * math.Pi
	}
	p := sweepArc(c, a, sweep)
	p[len(p)-1] = b
	return p, math.Abs(sweep) * dist(c, a)
}

// outline joins the Edge.Cuts pieces into closed loops. Ends closer than
// 0.01 mm count as touching.
func (b *Board) outline(edges [][]point) {
	const tol = 0.01
	if len(edges) == 0 {
		return
	}
	b.HasOutline = true
	b.Min, b.Max = point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	for _, e := range edges {
		for _, p := range e {
			b.Min = point{math.Min(b.Min.x, p.x), math.Min(b.Min.y, p.y)}
			b.Max = point{math.Max(b.Max.x, p.x), math.Max(b.Max.y, p.y)}
		}
	}
	type end struct{ edge, side int }
	cell := func(p point) [2]int64 { return [2]int64{int64(math.Floor(p.x / tol)), int64(math.Floor(p.y / tol))} }
	ends := map[[2]int64][]end{}
	for i, e := range edges {
		if dist(e[0], e[len(e)-1]) > tol || len(e) == 2 {
			ends[cell(e[0])] = append(ends[cell(e[0])], end{i, 0})
			ends[cell(e[len(e)-1])] = append(ends[cell(e[len(e)-1])], end{i, 1})
		}
	}
	used := make([]bool, len(edges))
	next := func(p point) (end, bool) {
		c := cell(p)
		best, found, near := end{}, false, tol
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for _, e := range ends[[2]int64{c[0] + dx, c[1] + dy}] {
					q := edges[e.edge]
					at := q[0]
					if e.side == 1 {
						at = q[len(q)-1]
					}
					if d := dist(p, at); !used[e.edge] && d <= near {
						best, found, near = e, true, d
					}
				}
			}
		}
		return best, found
	}
	for i, e := range edges {
		if used[i] {
			continue
		}
		used[i] = true
		chain := slices.Clone(e)
		for dist(chain[0], chain[len(chain)-1]) > tol || len(chain) == 2 {
			n, ok := next(chain[len(chain)-1])
			if !ok {
				break
			}
			used[n.edge] = true
			q := slices.Clone(edges[n.edge])
			if n.side == 1 {
				slices.Reverse(q)
			}
			chain = append(chain, q[1:]...)
		}
		if len(chain) > 2 && dist(chain[0], chain[len(chain)-1]) <= tol {
			b.Loops = append(b.Loops, chain)
		} else {
			b.Open = append(b.Open, chain[0], chain[len(chain)-1])
		}
	}
	sort.SliceStable(b.Loops, func(i, j int) bool { return area(b.Loops[i]) > area(b.Loops[j]) })
	if len(b.Loops) > 3000 { // nesting is found pair by pair
		b.Area = math.NaN()
		return
	}
	// A loop inside an odd number of larger loops is a hole.
	for i, l := range b.Loops {
		depth := 0
		for _, o := range b.Loops[:i] {
			if inside(l[0], o) {
				depth++
			}
		}
		if depth%2 == 0 {
			b.Area += area(l)
		} else {
			b.Area -= area(l)
		}
	}
}

func area(p []point) float64 {
	s := 0.0
	for i := range p {
		q := p[(i+1)%len(p)]
		s += p[i].x*q.y - q.x*p[i].y
	}
	return math.Abs(s) / 2
}

func inside(p point, poly []point) bool {
	in := false
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

func (p Pad) on(layer string) bool {
	return slices.ContainsFunc(p.Layers, func(l string) bool {
		return l == layer || l == "*.Cu" || (l == "F&B.Cu" && (layer == "F.Cu" || layer == "B.Cu"))
	})
}

// svg draws the board. Only numbers from the file reach the picture.
func (b *Board) svg(layers []string) []byte {
	lo, hi := b.Min, b.Max
	if !b.HasOutline {
		lo, hi = point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
		grow := func(p point) {
			lo = point{math.Min(lo.x, p.x), math.Min(lo.y, p.y)}
			hi = point{math.Max(hi.x, p.x), math.Max(hi.y, p.y)}
		}
		for _, f := range b.Footprints {
			grow(f.At)
			for _, p := range f.Pads {
				grow(p.At)
			}
		}
		for _, t := range b.Tracks {
			for _, p := range t.Points {
				grow(p)
			}
		}
		if lo.x > hi.x {
			lo, hi = point{}, point{10, 10}
		}
	}
	w, h := hi.x-lo.x, hi.y-lo.y
	m := math.Max(1, 0.03*math.Max(w, h))
	f := func(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }
	line := func(sb *strings.Builder, pts []point, closed bool) {
		for i, p := range pts {
			if i == 0 {
				sb.WriteString("M")
			} else {
				sb.WriteString("L")
			}
			sb.WriteString(f(p.x) + " " + f(p.y))
		}
		if closed {
			sb.WriteString("Z")
		}
	}
	var s strings.Builder
	fmt.Fprintf(&s, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%s %s %s %s" width="900" height="%s">`+"\n", f(lo.x-m), f(lo.y-m), f(w+2*m), f(h+2*m), f(900*(h+2*m)/(w+2*m)))
	fmt.Fprintf(&s, `<rect x="%s" y="%s" width="%s" height="%s" fill="#10151c"/>`+"\n", f(lo.x-m), f(lo.y-m), f(w+2*m), f(h+2*m))
	if len(b.Loops) > 0 {
		s.WriteString(`<path fill="#16392b" fill-rule="evenodd" stroke="#e8d44d" stroke-width="` + f(m/12) + `" d="`)
		for _, l := range b.Loops {
			line(&s, l, true)
		}
		s.WriteString("\"/>\n")
	}
	colors := map[string]string{"F.Cu": "#d9534f", "B.Cu": "#4f8fd9"}
	inner := []string{"#c9a227", "#5bb974", "#b678c4", "#d98a4f"}
	order := slices.Clone(layers)
	slices.Reverse(order) // front on top
	for i, layer := range order {
		color := colors[layer]
		if color == "" {
			color = inner[i%len(inner)]
		}
		s.WriteString(`<g fill="none" stroke-linecap="round" stroke-linejoin="round" stroke-opacity="0.85" stroke="` + color + "\">\n")
		for _, z := range b.Zones {
			if z.Keepout || !slices.ContainsFunc(z.Layers, func(l string) bool {
				return l == layer || l == "*.Cu" || (l == "F&B.Cu" && (layer == "F.Cu" || layer == "B.Cu"))
			}) {
				continue
			}
			s.WriteString(`<path fill="` + color + `" fill-opacity="0.12" stroke-width="` + f(m/25) + `" d="`)
			for _, p := range z.Outline {
				line(&s, p, true)
			}
			s.WriteString("\"/>\n")
		}
		byWidth := map[float64]*strings.Builder{}
		var widths []float64
		for _, t := range b.Tracks {
			if t.Layer != layer {
				continue
			}
			if byWidth[t.Width] == nil {
				byWidth[t.Width] = &strings.Builder{}
				widths = append(widths, t.Width)
			}
			line(byWidth[t.Width], t.Points, false)
		}
		sort.Float64s(widths)
		for _, w := range widths {
			s.WriteString(`<path stroke-width="` + f(w) + `" d="` + byWidth[w].String() + "\"/>\n")
		}
		s.WriteString("</g>\n<g fill=\"" + color + "\">\n")
		for _, fp := range b.Footprints {
			for _, p := range fp.Pads {
				if !p.on(layer) {
					continue
				}
				if p.Shape == "circle" {
					fmt.Fprintf(&s, `<circle cx="%s" cy="%s" r="%s"/>`+"\n", f(p.At.x), f(p.At.y), f(p.W/2))
					continue
				}
				r := 0.0
				switch p.Shape {
				case "oval":
					r = math.Min(p.W, p.H) / 2
				case "roundrect":
					r = math.Min(p.W, p.H) / 4
				}
				fmt.Fprintf(&s, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" transform="rotate(%s %s %s)"/>`+"\n", f(p.At.x-p.W/2), f(p.At.y-p.H/2), f(p.W), f(p.H), f(r), f(-p.Angle), f(p.At.x), f(p.At.y))
			}
		}
		s.WriteString("</g>\n")
	}
	s.WriteString("<g>\n")
	for _, v := range b.Vias {
		fmt.Fprintf(&s, `<circle cx="%s" cy="%s" r="%s" fill="#c0c7cf"/><circle cx="%s" cy="%s" r="%s" fill="#10151c"/>`+"\n", f(v.At.x), f(v.At.y), f(v.Size/2), f(v.At.x), f(v.At.y), f(v.Drill/2))
	}
	for _, fp := range b.Footprints {
		for _, p := range fp.Pads {
			if p.Drill > 0 {
				fmt.Fprintf(&s, `<circle cx="%s" cy="%s" r="%s" fill="#10151c"/>`+"\n", f(p.At.x), f(p.At.y), f(p.Drill/2))
			}
		}
	}
	s.WriteString("</g>\n</svg>\n")
	return []byte(s.String())
}

const maxRows = 2000

func capRows(r *op.Result, what string, rows [][]any) [][]any {
	if len(rows) > maxRows {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the %s table shows %d of %d rows", what, maxRows, len(rows)))
		return rows[:maxRows]
	}
	return rows
}

var opBoard = op.Func{S: op.Spec{
	ID: "kicad.board", Domain: domain, Title: "Inspect a KiCad board",
	Summary: "Reads a .kicad_pcb file: outline, layers, footprints, nets, tracks and vias, with a picture per copper layer. KiCad is not needed.",
	Params:  schema.Obj(schema.R("board", schema.FilePath("Board", ".kicad_pcb"))),
	Metrics: []op.MetricDoc{
		{Name: "footprints", Description: "Number of footprints."},
		{Name: "pads", Description: "Number of pads."},
		{Name: "nets", Description: "Number of named nets."},
		{Name: "copper_layers", Description: "Number of copper layers."},
		{Name: "board_width", Unit: "mm", Description: "Width of the outline (centre line of Edge.Cuts)."},
		{Name: "board_height", Unit: "mm", Description: "Height of the outline."},
		{Name: "board_area", Unit: "mm^2", Description: "Area inside the outline, without cutouts. Only for a closed outline."},
		{Name: "board_thickness", Unit: "mm", Description: "As stated in the file."},
		{Name: "tracks", Description: "Number of track segments and arcs."},
		{Name: "track_length", Unit: "mm", Description: "Total length."},
		{Name: "min_track_width", Unit: "mm", Description: "Narrowest track."},
		{Name: "vias", Description: "Number of vias."},
		{Name: "min_drill", Unit: "mm", Description: "Smallest hole of a via or plated pad."},
		{Name: "smd_footprints", Description: "Footprints marked SMD."},
		{Name: "outline_closed", Description: "1 when Edge.Cuts forms closed loops, else 0."},
	},
	Assumptions: []string{
		"A summary of what the file states, not a design rule check: clearances, connectivity and zone fills are not checked. Use kicad.drc for that.",
		"Custom, trapezoid and chamfered pads are drawn as rectangles; zones are drawn by their outline.",
	},
}, F: func(_ context.Context, env *op.Env) (*op.Result, error) {
	file := env.Str("board")
	data, err := env.Read(file, maxKiCadBytes)
	if err != nil {
		return nil, err
	}
	b, err := parseBoard(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path.Base(file), err)
	}
	r := &op.Result{}
	pads, smd := 0, 0
	minDrill, minWidth, total := math.Inf(1), math.Inf(1), 0.0
	type netInfo struct {
		pads, vias int
		length     float64
	}
	nets := map[string]*netInfo{}
	for _, n := range b.Nets {
		nets[n] = &netInfo{}
	}
	seen := map[string]bool{}
	rows := [][]any{}
	for _, f := range b.Footprints {
		pads += len(f.Pads)
		if f.Attr == "smd" {
			smd++
		}
		if f.Ref != "" && !strings.HasSuffix(f.Ref, "*") && f.Ref != "REF**" && seen[f.Ref] {
			r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: "warning", Message: "reference " + clip(f.Ref, 40) + " is used more than once", File: file, Line: f.line})
		}
		seen[f.Ref] = true
		numbers := map[string]bool{}
		for _, p := range f.Pads {
			if p.Drill > 0 && p.Kind != "np_thru_hole" {
				minDrill = math.Min(minDrill, p.Drill)
			}
			if n := nets[p.Net]; n != nil && !numbers[p.Number+"\x00"+p.Net] {
				numbers[p.Number+"\x00"+p.Net] = true
				n.pads++
			}
		}
		rows = append(rows, []any{clip(f.Ref, 60), clip(f.Value, 80), clip(f.Lib, 120), f.Side, f.At.x, f.At.y, f.Angle, len(f.Pads)})
	}
	layer := map[string]*[2]float64{}
	for _, t := range b.Tracks {
		total += t.Length
		minWidth = math.Min(minWidth, t.Width)
		if layer[t.Layer] == nil {
			layer[t.Layer] = &[2]float64{}
		}
		layer[t.Layer][0]++
		layer[t.Layer][1] += t.Length
		if n := nets[t.Net]; n != nil {
			n.length += t.Length
		}
	}
	for _, v := range b.Vias {
		minDrill = math.Min(minDrill, v.Drill)
		if n := nets[v.Net]; n != nil {
			n.vias++
		}
	}
	r.Set("footprints", op.M(float64(len(b.Footprints)), "", "Footprints"))
	r.Set("smd_footprints", op.M(float64(smd), "", "Footprints marked SMD"))
	r.Set("pads", op.M(float64(pads), "", "Pads"))
	r.Set("nets", op.M(float64(len(b.Nets)), "", "Named nets"))
	r.Set("copper_layers", op.M(float64(len(b.copper())), "", "Copper layers"))
	r.Set("tracks", op.M(float64(len(b.Tracks)), "", "Track segments and arcs"))
	r.Set("track_length", op.M(total, "mm", "Total track length"))
	r.Set("vias", op.M(float64(len(b.Vias)), "", "Vias"))
	if b.Thickness > 0 {
		r.Set("board_thickness", op.M(b.Thickness, "mm", "Board thickness"))
	}
	if !math.IsInf(minWidth, 0) {
		r.Set("min_track_width", op.M(minWidth, "mm", "Narrowest track"))
	}
	if !math.IsInf(minDrill, 0) {
		r.Set("min_drill", op.M(minDrill, "mm", "Smallest plated hole"))
	}
	closed := 0.0
	switch {
	case !b.HasOutline:
		r.Warnings = append(r.Warnings, "the board has no outline on Edge.Cuts")
	case len(b.Open) > 0 || len(b.Loops) == 0:
		msg := "the outline on Edge.Cuts does not close"
		if len(b.Open) > 0 {
			msg += fmt.Sprintf(" near (%.3f, %.3f) mm", b.Open[0].x, b.Open[0].y)
		}
		r.Warnings = append(r.Warnings, msg)
	default:
		closed = 1
		if math.IsNaN(b.Area) {
			r.Warnings = append(r.Warnings, "the outline has more than 3000 cutouts, so the area is not computed")
		} else {
			r.Set("board_area", op.M(b.Area, "mm^2", "Inside the outline, without cutouts"))
		}
	}
	r.Set("outline_closed", op.M(closed, "", "1 when the outline closes"))
	if b.HasOutline {
		r.Set("board_width", op.M(b.Max.x-b.Min.x, "mm", "Outline width"))
		r.Set("board_height", op.M(b.Max.y-b.Min.y, "mm", "Outline height"))
	}
	copper := b.copper()
	picture := func(name, title string, layers []string) error {
		if _, err := env.Write(name, b.svg(layers)); err != nil {
			return err
		}
		r.Add(op.View{Type: op.ViewImage, Title: title, File: name})
		return nil
	}
	if err := picture("board.svg", "Board", copper); err != nil {
		return nil, err
	}
	if len(copper) > 1 {
		for i, l := range copper {
			if i >= 8 {
				r.Warnings = append(r.Warnings, "only the first 8 copper layers are drawn on their own")
				break
			}
			if err := picture(fmt.Sprintf("layer-%d.svg", i+1), clip(l, 40), []string{l}); err != nil {
				return nil, err
			}
		}
	}
	r.Add(op.TableView("Footprints", []op.Column{{Name: "Ref"}, {Name: "Value"}, {Name: "Footprint"}, {Name: "Side"}, {Name: "x", Unit: "mm"}, {Name: "y", Unit: "mm"}, {Name: "Rotation", Unit: "deg"}, {Name: "Pads"}}, capRows(r, "footprint", rows)))
	rows = [][]any{}
	single := 0
	for _, n := range b.Nets {
		i := nets[n]
		if i.pads == 1 && !strings.HasPrefix(n, "unconnected-") {
			single++
		}
		rows = append(rows, []any{clip(n, 120), i.pads, i.length, i.vias})
	}
	if single > 0 {
		r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: "info", Message: fmt.Sprintf("%d nets reach only one pad", single), File: file})
	}
	r.Add(op.TableView("Nets", []op.Column{{Name: "Net"}, {Name: "Pads"}, {Name: "Track length", Unit: "mm"}, {Name: "Vias"}}, capRows(r, "net", rows)))
	rows = [][]any{}
	for _, l := range b.Layers {
		n := layer[l.Name]
		if n == nil {
			n = &[2]float64{}
		}
		rows = append(rows, []any{clip(l.Name, 60), clip(l.Kind, 40), n[0], n[1]})
	}
	r.Add(op.TableView("Layers", []op.Column{{Name: "Layer"}, {Name: "Type"}, {Name: "Tracks"}, {Name: "Track length", Unit: "mm"}}, capRows(r, "layer", rows)))
	r.Add(aboutView(b.Title, b.Rev, b.Version, b.Generator))
	return r, nil
}}

func aboutView(title, rev, version, generator string) op.View {
	return op.TableView("File", []op.Column{{Name: "Property"}, {Name: "Value"}}, [][]any{
		{"Title", clip(title, 200)}, {"Revision", clip(rev, 60)}, {"File format version", clip(version, 40)}, {"Written by", clip(generator, 60)},
	})
}
