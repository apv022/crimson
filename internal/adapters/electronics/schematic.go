package electronics

import (
	"context"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Schematic is one sheet of a .kicad_sch file.
type Schematic struct {
	Version, Generator, Title, Rev string
	Symbols                        []Symbol
	Sheets                         [][2]string // name, file
	Nets                           []Net
	Wires                          [][2]point
	NoConnects                     int
	Labels                         int
	Buses                          int
	Repeated                       bool // the sheet is used more than once
	Missing                        []string
}

type Symbol struct {
	Ref, Value, Footprint, Lib string
	Unit                       int
	Power, DNP                 bool
	Pins                       []Pin
	At                         point
	line                       int
}

type Pin struct {
	Number, Name, Kind string
	Hidden             bool
	At                 point // on the sheet
}

type Net struct {
	Name string
	Pins []string // "R1.2", sorted
}

var unitRe = regexp.MustCompile(`_(\d+)_(\d+)$`)

type libSymbol struct {
	power bool
	pins  map[[2]int][]Pin // unit and body style
}

func readLib(n *sexpr) libSymbol {
	l := libSymbol{power: n.flag("power"), pins: map[[2]int][]Pin{}}
	for _, s := range n.all("symbol") {
		m := unitRe.FindStringSubmatch(s.str(1))
		if m == nil {
			continue
		}
		u, _ := strconv.Atoi(m[1])
		style, _ := strconv.Atoi(m[2])
		for _, p := range s.all("pin") {
			l.pins[[2]int{u, style}] = append(l.pins[[2]int{u, style}], Pin{Number: p.get("number").str(1), Name: p.get("name").str(1), Kind: p.str(1), Hidden: p.flag("hide"), At: p.get("at").point()})
		}
	}
	return l
}

type key struct{ x, y int64 }

func grid(p point) key { return key{int64(math.Round(p.x * 1e4)), int64(math.Round(p.y * 1e4))} }

func parseSchematic(data []byte) (*Schematic, error) {
	root, err := openKiCad(data, "kicad_sch")
	if err != nil {
		return nil, err
	}
	s := &Schematic{Version: root.get("version").str(1), Generator: root.get("generator").str(1)}
	if tb := root.get("title_block"); tb != nil {
		s.Title, s.Rev = tb.get("title").str(1), tb.get("rev").str(1)
	}
	lib := map[string]libSymbol{}
	for _, l := range root.get("lib_symbols").all("symbol") {
		lib[l.str(1)] = readLib(l)
	}
	g := groups{}
	node := func(p point) string { k := grid(p); return fmt.Sprintf("@%d,%d", k.x, k.y) }
	type label struct {
		text, scope string
		at          point
	}
	var labels []label
	var junctions []point
	for _, k := range root.kids {
		switch k.name() {
		case "wire":
			if p := readPoints(k.get("pts")); len(p) == 2 {
				s.Wires = append(s.Wires, [2]point{p[0], p[1]})
				g.join(node(p[0]), node(p[1]))
			}
		case "junction":
			junctions = append(junctions, k.get("at").point())
		case "bus", "bus_entry":
			s.Buses++
		case "no_connect":
			s.NoConnects++
		case "label", "global_label", "hierarchical_label":
			labels = append(labels, label{k.str(1), k.name(), k.get("at").point()})
		case "sheet":
			name, file := k.property("Sheetname"), k.property("Sheetfile")
			if name == "" { // KiCad 6
				name, file = k.property("Sheet name"), k.property("Sheet file")
			}
			s.Sheets = append(s.Sheets, [2]string{name, file})
			for _, p := range k.all("pin") {
				g.find(node(p.get("at").point()))
			}
		case "symbol":
			sym := placeSymbol(k, lib)
			if _, ok := lib[sym.Lib]; !ok {
				s.Missing = append(s.Missing, sym.Lib)
			}
			for _, pr := range k.get("instances").all("project") {
				refs := map[string]bool{}
				for _, p := range pr.all("path") {
					refs[p.get("reference").str(1)] = true
				}
				s.Repeated = s.Repeated || len(refs) > 1
			}
			s.Symbols = append(s.Symbols, sym)
		}
	}
	s.Labels = len(labels)
	if ends := len(labels) + len(junctions); len(s.Wires)*ends > 1_000_000_000 {
		return nil, fmt.Errorf("the sheet has %d wires and %d labels and junctions, more than Crimson traces", len(s.Wires), ends)
	}
	// Junctions and labels connect anywhere along a wire; plain wire ends
	// and pins only connect end to end, which is how KiCad saves them.
	touch := func(p point) {
		for _, w := range s.Wires {
			if onSegment(p, w[0], w[1]) {
				g.join(node(p), node(w[0]))
			}
		}
	}
	for _, p := range junctions {
		touch(p)
	}
	names := map[string]map[string]int{} // group to name to rank
	add := func(n, name string, rank int) {
		if names[n] == nil {
			names[n] = map[string]int{}
		}
		names[n][name] = max(names[n][name], rank)
	}
	for _, l := range labels {
		touch(l.at)
		// The text is the shared connection: local labels join within the
		// sheet, global ones and power symbols by their own name.
		scope := "sheet:"
		if l.scope == "global_label" {
			scope = "global:"
		}
		g.join(node(l.at), scope+l.text)
	}
	for _, sym := range s.Symbols {
		for _, p := range sym.Pins {
			g.find(node(p.At))
			switch {
			case sym.Power && p.Kind == "power_in": // not PWR_FLAG, whose pin is an output
				g.join(node(p.At), "global:"+sym.Value)
			case p.Hidden && p.Kind == "power_in" && p.Name != "" && p.Name != "~":
				g.join(node(p.At), "global:"+p.Name)
			}
		}
	}
	for _, l := range labels {
		rank := map[string]int{"global_label": 4, "hierarchical_label": 2, "label": 1}[l.scope]
		add(g.find(node(l.at)), l.text, rank)
	}
	pins := map[string]map[string]bool{}
	for _, sym := range s.Symbols {
		for _, p := range sym.Pins {
			root := g.find(node(p.At))
			if sym.Power {
				if p.Kind == "power_in" {
					add(root, sym.Value, 3)
				}
				continue
			}
			if strings.HasPrefix(sym.Ref, "#") {
				continue
			}
			if p.Hidden && p.Kind == "power_in" {
				add(root, p.Name, 3)
			}
			if pins[root] == nil {
				pins[root] = map[string]bool{}
			}
			pins[root][sym.Ref+"."+p.Number] = true
		}
	}
	for root, set := range pins {
		n := Net{}
		for p := range set {
			n.Pins = append(n.Pins, p)
		}
		sort.Strings(n.Pins)
		best := 0
		for name, rank := range names[root] {
			if rank > best || (rank == best && name < n.Name) {
				n.Name, best = name, rank
			}
		}
		if n.Name == "" {
			ref, pin, _ := strings.Cut(n.Pins[0], ".")
			n.Name = "Net-(" + ref + "-Pad" + pin + ")"
			if len(n.Pins) == 1 {
				n.Name = "unconnected-(" + ref + "-Pad" + pin + ")"
			}
		}
		s.Nets = append(s.Nets, n)
	}
	sort.Slice(s.Nets, func(i, j int) bool {
		if s.Nets[i].Name != s.Nets[j].Name {
			return s.Nets[i].Name < s.Nets[j].Name
		}
		return s.Nets[i].Pins[0] < s.Nets[j].Pins[0]
	})
	return s, nil
}

func onSegment(p, a, b point) bool {
	const e = 1e-4
	if p.x < math.Min(a.x, b.x)-e || p.x > math.Max(a.x, b.x)+e || p.y < math.Min(a.y, b.y)-e || p.y > math.Max(a.y, b.y)+e {
		return false
	}
	return math.Abs((b.x-a.x)*(p.y-a.y)-(b.y-a.y)*(p.x-a.x)) <= e*math.Max(dist(a, b), e)
}

func placeSymbol(n *sexpr, lib map[string]libSymbol) Symbol {
	at := n.get("at")
	sym := Symbol{Lib: n.get("lib_id").str(1), Ref: n.property("Reference"), Value: n.property("Value"), Footprint: n.property("Footprint"),
		Unit: int(n.get("unit").num(1)), DNP: n.get("dnp").str(1) == "yes", At: at.point(), line: n.line}
	if name := n.get("lib_name").str(1); name != "" {
		sym.Lib = name // an edited copy kept in this file
	}
	style := 1
	for _, k := range []string{"convert", "body_style"} {
		if c := n.get(k); c != nil {
			style = int(c.num(1))
		}
	}
	if sym.Unit == 0 {
		sym.Unit = 1
	}
	l := lib[sym.Lib]
	sym.Power = l.power
	sin, cos := math.Sincos(at.num(3) * math.Pi / 180)
	sin, cos = math.Round(sin), math.Round(cos) // only right angles exist
	mirror := n.get("mirror").str(1)
	for _, u := range []int{0, sym.Unit} {
		for _, st := range []int{0, style} {
			for _, p := range l.pins[[2]int{u, st}] {
				// Library y points up. Rotate counter-clockwise, flip, then
				// turn y down.
				x, y := p.At.x*cos-p.At.y*sin, p.At.x*sin+p.At.y*cos
				switch mirror {
				case "x":
					y = -y
				case "y":
					x = -x
				}
				p.At = point{sym.At.x + x, sym.At.y - y}
				sym.Pins = append(sym.Pins, p)
			}
		}
	}
	return sym
}

var opSchematic = op.Func{S: op.Spec{
	ID: "kicad.schematic", Domain: domain, Title: "Inspect a KiCad schematic",
	Summary: "Reads one .kicad_sch sheet: components, nets traced from wires, pins and labels, and sub-sheets. KiCad is not needed.",
	Params:  schema.Obj(schema.R("schematic", schema.FilePath("Schematic", ".kicad_sch"))),
	Metrics: []op.MetricDoc{
		{Name: "components", Description: "Parts, counting a part drawn in several units once and leaving out power symbols."},
		{Name: "nets", Description: "Nets that join two or more pins on this sheet."},
		{Name: "unconnected_pins", Description: "Pins that reach no other pin or label on this sheet."},
		{Name: "no_connects", Description: "No-connect flags."},
		{Name: "sheets", Description: "Sub-sheets this sheet refers to."},
		{Name: "without_footprint", Description: "Parts with no footprint assigned."},
	},
	Assumptions: []string{
		"One sheet at a time: sub-sheets are listed, not opened, so nets that continue on another sheet appear cut.",
		"Buses are not traced. This is not an electrical rule check; use kicad.erc for that.",
	},
}, F: func(_ context.Context, env *op.Env) (*op.Result, error) {
	file := env.Str("schematic")
	data, err := env.Read(file, maxKiCadBytes)
	if err != nil {
		return nil, err
	}
	s, err := parseSchematic(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path.Base(file), err)
	}
	r := &op.Result{}
	parts := map[string]*Symbol{}
	count := map[string]int{}
	var order []string
	for i := range s.Symbols {
		y := &s.Symbols[i]
		if y.Power || strings.HasPrefix(y.Ref, "#") {
			continue
		}
		id := y.Ref
		if strings.HasSuffix(id, "?") || id == "" {
			id += "\x00" + strconv.Itoa(i)
			r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: "warning", Message: "a " + clip(y.Lib, 60) + " has no number yet (" + clip(y.Ref, 20) + ")", File: file, Line: y.line})
		}
		if parts[id] == nil {
			parts[id] = y
			order = append(order, id)
		} else if parts[id].Unit == y.Unit {
			r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: "warning", Message: "reference " + clip(y.Ref, 40) + " is used more than once", File: file, Line: y.line})
		}
		count[id] += len(y.Pins)
	}
	sort.SliceStable(order, func(i, j int) bool { return naturalLess(order[i], order[j]) })
	rows, bare := [][]any{}, 0
	for _, id := range order {
		p := parts[id]
		if p.Footprint == "" {
			bare++
		}
		rows = append(rows, []any{clip(p.Ref, 60), clip(p.Value, 80), clip(p.Footprint, 120), clip(p.Lib, 80), count[id]})
	}
	r.Set("components", op.M(float64(len(order)), "", "Parts on this sheet"))
	r.Set("without_footprint", op.M(float64(bare), "", "Parts with no footprint"))
	r.Set("sheets", op.M(float64(len(s.Sheets)), "", "Sub-sheets"))
	r.Set("no_connects", op.M(float64(s.NoConnects), "", "No-connect flags"))
	r.Add(op.TableView("Components", []op.Column{{Name: "Ref"}, {Name: "Value"}, {Name: "Footprint"}, {Name: "Symbol"}, {Name: "Pins"}}, capRows(r, "component", rows)))
	rows = [][]any{}
	joined, loose := 0, 0
	for _, n := range s.Nets {
		if len(n.Pins) > 1 {
			joined++
		} else if strings.HasPrefix(n.Name, "unconnected-") {
			loose++
			continue
		}
		rows = append(rows, []any{clip(n.Name, 120), len(n.Pins), clip(strings.Join(n.Pins, " "), 400)})
	}
	r.Set("nets", op.M(float64(joined), "", "Nets joining two or more pins"))
	r.Set("unconnected_pins", op.M(float64(loose), "", "Pins that reach nothing else"))
	r.Add(op.TableView("Nets", []op.Column{{Name: "Net"}, {Name: "Pins"}, {Name: "Connected"}}, capRows(r, "net", rows)))
	if len(s.Sheets) > 0 {
		rows = [][]any{}
		for _, x := range s.Sheets {
			rows = append(rows, []any{clip(x[0], 80), clip(x[1], 200)})
		}
		r.Add(op.TableView("Sub-sheets", []op.Column{{Name: "Name"}, {Name: "File"}}, capRows(r, "sheet", rows)))
		r.Warnings = append(r.Warnings, "this sheet has sub-sheets; nets that continue there are cut off here")
	}
	if s.Buses > 0 {
		r.Warnings = append(r.Warnings, "buses are not traced, so signals joined only by a bus may show as separate nets")
	}
	if s.Repeated {
		r.Warnings = append(r.Warnings, "this sheet is used more than once; references are shown for one use")
	}
	if len(s.Missing) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d symbols have no drawing in the file, so their pins are unknown (first: %s)", len(s.Missing), clip(s.Missing[0], 80)))
	}
	r.Add(aboutView(s.Title, s.Rev, s.Version, s.Generator))
	return r, nil
}}

// naturalLess sorts R2 before R10.
func naturalLess(a, b string) bool {
	split := func(s string) (string, int) {
		s, _, _ = strings.Cut(s, "\x00")
		i := len(s)
		for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
			i--
		}
		n, _ := strconv.Atoi(s[i:])
		return s[:i], n
	}
	pa, na := split(a)
	pb, nb := split(b)
	if pa != pb {
		return pa < pb
	}
	return na < nb
}
