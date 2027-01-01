package fem

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Support holds selected nodes in some directions.
type Support struct {
	Name string
	At   Selector
	Hold [3]bool
}

// Load is a total force, a pressure or gravity.
type Load struct {
	Name     string
	Kind     string // force, pressure, gravity
	At       Selector
	Vector   vec     // N, or m/s^2 for gravity
	Pressure float64 // MPa, pushing into the part
}

// Probe reports results at a point inside or on the part.
type Probe struct {
	Name  string
	Point vec
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func nameField(doc string) schema.Field {
	return schema.F("name", schema.Str("Name").Doc(doc+" Lower-case letters, digits and _."))
}

func listOf(title string, limit int, fields ...schema.Field) *schema.Schema {
	s := schema.ArrayOf(title, schema.Obj(fields...))
	s.MaxItems = limit
	return s
}

func supportsField() schema.Field {
	return schema.F("supports", listOf("Supports", 50, append(append([]schema.Field{nameField("Used in messages.")}, selectorFields()...),
		schema.F("x", schema.Bool("Hold x").With(true)), schema.F("y", schema.Bool("Hold y").With(true)), schema.F("z", schema.Bool("Hold z").With(true)))...).
		With([]any{map[string]any{"on": "side", "side": "x_min"}}))
}

func loadsField() schema.Field {
	return schema.F("loads", listOf("Loads", 50, append(append([]schema.Field{nameField("Used in messages."),
		schema.F("kind", schema.Pick("Kind", "force", "pressure", "gravity").Doc("force: a total force spread evenly over the faces. pressure: pushes into the faces. gravity: acts on the whole part."))},
		selectorFields()...),
		schema.F("force", vec3("Total force x, y, z", "N")),
		schema.F("pressure", schema.Qty("Pressure", "MPa").Range(-1e9, 1e9)),
		schema.F("acceleration", vec3("Gravity x, y, z", "m/s^2").Doc("Empty is 9.80665 m/s^2 along -z.")))...).
		With([]any{map[string]any{"kind": "force", "on": "side", "side": "x_max", "force": []any{0.0, 0.0, -100.0}}}))
}

func probesField(doc string) schema.Field {
	return schema.F("probes", listOf("Probes", 50, nameField("Starts the metric names."), schema.F("point", vec3("Point x, y, z", "mm"))).Doc(doc))
}

func items(v any) []map[string]any {
	l, _ := v.([]any)
	out := make([]map[string]any, len(l))
	for i, x := range l {
		out[i], _ = x.(map[string]any)
	}
	return out
}

func itemName(m map[string]any, kind string, i int) (string, error) {
	n, _ := m["name"].(string)
	if n == "" {
		return fmt.Sprintf("%s_%d", kind, i+1), nil
	}
	if !nameRe.MatchString(n) {
		return "", fmt.Errorf("name %q: use lower-case letters, digits and _, starting with a letter", n)
	}
	return n, nil
}

func parseSupports(v any) ([]Support, error) {
	var out []Support
	for i, m := range items(v) {
		at := fmt.Sprintf("supports[%d]", i)
		s := Support{}
		var err error
		if s.Name, err = itemName(m, "support", i); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if s.At, err = parseSelector(m, at); err != nil {
			return nil, err
		}
		for k, a := range []string{"x", "y", "z"} {
			s.Hold[k], _ = m[a].(bool)
		}
		if s.Hold == [3]bool{} {
			return nil, fmt.Errorf("%s holds no direction", at)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("add at least one support")
	}
	return out, nil
}

func parseLoads(v any) ([]Load, error) {
	var out []Load
	for i, m := range items(v) {
		at := fmt.Sprintf("loads[%d]", i)
		l := Load{Pressure: num(m, "pressure")}
		l.Kind, _ = m["kind"].(string)
		var err error
		if l.Name, err = itemName(m, "load", i); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if l.Kind != "gravity" {
			if l.At, err = parseSelector(m, at); err != nil {
				return nil, err
			}
		}
		switch l.Kind {
		case "force":
			if l.Vector, err = vecOf(m["force"], at+".force", true); err != nil {
				return nil, err
			}
			if l.Vector == (vec{}) {
				return nil, fmt.Errorf("%s: the force is zero", at)
			}
		case "pressure":
			if l.Pressure == 0 {
				return nil, fmt.Errorf("%s needs a pressure", at)
			}
			if l.At.On == "point" {
				return nil, fmt.Errorf("%s: a pressure needs a face, not a point", at)
			}
		case "gravity":
			if l.Vector, err = vecOf(m["acceleration"], at+".acceleration", false); err != nil {
				return nil, err
			}
			if l.Vector == (vec{}) {
				l.Vector = vec{0, 0, -9.80665}
			}
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil, errors.New("add at least one load")
	}
	return out, nil
}

func parseProbes(v any) ([]Probe, error) {
	var out []Probe
	seen := map[string]bool{}
	for i, m := range items(v) {
		at := fmt.Sprintf("probes[%d]", i)
		p := Probe{}
		var err error
		if p.Name, err = itemName(m, "probe", i); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("two probes are called %q", p.Name)
		}
		seen[p.Name] = true
		if p.Point, err = vecOf(m["point"], at+".point", true); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Static is a linear static study of one part.
type Static struct {
	Geometry  *Geometry
	Mesh      MeshOptions
	Material  Material
	Supports  []Support
	Loads     []Load
	Probes    []Probe
	Exclusion float64 // mm around supports and point loads left out of the peak stress
}

// Run meshes, solves and reports.
func (s *Static) Run(ctx context.Context, env *op.Env) (*op.Result, error) {
	m, warnings, err := s.Geometry.Generate(ctx, env, s.Mesh)
	if err != nil {
		return nil, err
	}
	res := &op.Result{Warnings: warnings}
	m.metrics(res)
	if s.Mesh.Order == 1 {
		res.Warnings = append(res.Warnings, "4-node tetrahedra are much too stiff in bending; use order 2 for results you rely on.")
	}

	held := map[[2]int]bool{}
	var heldNodes []int
	supported := map[int]bool{}
	d := &deck{}
	d.line("** Written by Crimson. Units: mm, N, tonne, s, MPa.")
	d.mesh(m)
	for _, sp := range s.Supports {
		nodes, err := m.NodesOf(sp.At)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sp.Name, err)
		}
		for _, n := range nodes {
			if !supported[n] {
				supported[n] = true
				heldNodes = append(heldNodes, n)
			}
			for k := range 3 {
				if sp.Hold[k] {
					held[[2]int{n, k}] = true
				}
			}
		}
	}
	if !m.fixed(held) {
		return nil, errors.New("the supports leave the part free to slide or turn; hold it in more directions")
	}
	d.nodeSet("HELD", heldNodes)

	force := make([]vec, len(m.Nodes))
	var applied vec
	var gravity []vec
	keepOut := append([]int{}, heldNodes...)
	for _, l := range s.Loads {
		if l.Kind == "gravity" {
			if s.Material.Density == 0 {
				return nil, fmt.Errorf("%s: gravity needs the material's density", l.Name)
			}
			gravity = append(gravity, l.Vector)
			applied = add(applied, scale(l.Vector, m.Volume*s.Material.Density*1e-9))
			continue
		}
		if l.At.On == "point" {
			nodes, err := m.NodesOf(l.At)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", l.Name, err)
			}
			force[nodes[0]] = add(force[nodes[0]], l.Vector)
			applied = add(applied, l.Vector)
			keepOut = append(keepOut, nodes[0])
			res.Warnings = append(res.Warnings, l.Name+": the stress at a point load grows without limit as the mesh gets finer.")
			continue
		}
		faces, err := m.Select(l.At)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.Name, err)
		}
		area := 0.0
		for _, f := range faces {
			area += f.Area
		}
		for _, f := range faces {
			for _, t := range f.Tris {
				m.integrate(t, func(N []float64, _, n vec, w float64) {
					q := scale(l.Vector, norm(n)*w/area)
					if l.Kind == "pressure" {
						q = scale(n, -l.Pressure*w)
					}
					applied = add(applied, q)
					for i, node := range t.Nodes {
						force[node] = add(force[node], scale(q, N[i]))
					}
				})
			}
		}
		env.Logf("%s acts on %d face(s), %.6g mm^2", l.Name, len(faces), area)
	}

	mat := s.Material
	d.line("*MATERIAL, NAME=PART")
	d.line("*ELASTIC\n%.10g, %.10g", mat.Youngs, mat.Poisson)
	if len(gravity) > 0 {
		d.line("*DENSITY\n%.10g", mat.Density*1e-12) // tonne/mm^3
	}
	d.line("*SOLID SECTION, ELSET=EALL, MATERIAL=PART")
	d.line("*BOUNDARY")
	for _, n := range heldNodes {
		for k := range 3 {
			if held[[2]int{n, k}] {
				d.line("%d, %d", n+1, k+1)
			}
		}
	}
	d.line("*STEP\n*STATIC")
	head := false
	for n, f := range force {
		for k := range 3 {
			// Loads on held directions go straight into the support.
			if f[k] != 0 && !held[[2]int{n, k}] {
				if !head {
					d.line("*CLOAD")
					head = true
				}
				d.line("%d, %d, %.12g", n+1, k+1, f[k])
			}
		}
	}
	for _, g := range gravity {
		a := norm(g)
		d.line("*DLOAD\nEALL, GRAV, %.10g, %.10g, %.10g, %.10g", a*1000, g[0]/a, g[1]/a, g[2]/a)
	}
	d.line("*NODE FILE\nU\n*EL FILE\nS\n*NODE PRINT, NSET=HELD, TOTALS=ONLY\nRF\n*END STEP")

	env.Report(0.35, fmt.Sprintf("solving %d nodes", len(m.Nodes)))
	blocks, totals, warn, err := solveCCX(ctx, env, d, len(m.Nodes))
	res.Warnings = append(res.Warnings, warn...)
	if err != nil {
		return res, err
	}
	env.Report(0.9, "reading results")
	disp, stress := blocks["DISP"], blocks["STRESS"]
	if disp == nil || stress == nil {
		return res, errors.New("CalculiX finished without displacement and stress results")
	}

	// CalculiX's RF is the whole force at a node, so the loads that act on
	// held nodes come off to leave what the supports carry.
	var direct vec
	for _, n := range heldNodes {
		direct = add(direct, scale(force[n], -1))
	}
	if len(gravity) > 0 {
		body := m.spread()
		for _, n := range heldNodes {
			for _, g := range gravity {
				direct = add(direct, scale(g, -body[n]*mat.Density*1e-9))
			}
		}
	}
	U := make([]vec, len(disp))
	mag, vm := make([]float64, len(disp)), make([]float64, len(disp))
	peakU, peakS, peakAt := 0.0, 0.0, 0
	work := 0.0
	for i := range disp {
		U[i] = vec{disp[i][0], disp[i][1], disp[i][2]}
		mag[i], vm[i] = norm(U[i]), vonMises(stress[i])
		peakU = max(peakU, mag[i])
		if vm[i] > peakS {
			peakS, peakAt = vm[i], i
		}
		work += dot(force[i], U[i]) / 2
	}
	res.Set("max_displacement", op.M(peakU, "mm", "largest total displacement"))
	res.Set("max_von_mises", op.M(peakS, "MPa", "largest von Mises stress at a node (averaged between elements)"))
	if len(gravity) == 0 {
		res.Set("strain_energy", op.M(work/1000, "J", "half the work of the loads; it converges from below as the mesh gets finer"))
	}
	design := peakS
	if s.Exclusion > 0 {
		design = 0
		pts := make([]vec, len(keepOut))
		for i, n := range keepOut {
			pts[i] = m.Nodes[n]
		}
		near := newGrid(pts, s.Exclusion)
		left := 0
		for i := range vm {
			if !near.within(m.Nodes[i]) {
				left++
				design = max(design, vm[i])
			}
		}
		if left == 0 {
			return res, fmt.Errorf("stress_exclusion of %g mm leaves out the whole part, so there is no stress to judge; use a smaller distance", s.Exclusion)
		}
		res.Set("max_von_mises_away", op.M(design, "MPa", fmt.Sprintf("largest von Mises stress more than %g mm from supports and point loads", s.Exclusion)))
	}
	if mat.Yield > 0 && design > 0 {
		sf := mat.Yield / design
		res.Set("safety_factor", op.M(sf, "", "yield strength divided by the peak von Mises stress"))
		if sf < 1 {
			res.Warnings = append(res.Warnings, "The stress passes the yield strength, so the linear result no longer holds there.")
		}
	}
	if peakU > 0.05*norm(sub(m.Max, m.Min)) {
		res.Warnings = append(res.Warnings, "The displacement is more than 5 % of the part's size; small-displacement theory is doubtful.")
	}
	if supported[peakAt] && s.Exclusion == 0 {
		res.Warnings = append(res.Warnings, "The peak stress is on a support, where a perfectly rigid hold makes it grow with every finer mesh. Set stress_exclusion or use a probe.")
	}

	if len(totals) != 1 || len(totals[0].Values) != 3 {
		return res, errors.New("CalculiX wrote no reaction forces")
	}
	var reaction vec
	for k, a := range []string{"x", "y", "z"} {
		reaction[k] = totals[0].Values[k] + direct[k]
		res.Set("reaction_"+a, op.M(reaction[k], "N", "total support force along "+a))
	}
	scaleF := norm(applied)
	for _, f := range force {
		scaleF = max(scaleF, norm(f))
	}
	bal := norm(add(reaction, applied)) / scaleF
	res.Set("balance_error", op.M(bal, "", "support forces plus loads, relative to the loads; zero in equilibrium"))
	if !(bal <= brokenBalance) {
		return res, fmt.Errorf("the solver's support forces do not balance the loads (%.2g %% off); the results are wrong and should not be used", bal*100)
	}
	if bal > 1e-3 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("Loads and support forces do not balance (%.2g %%).", bal*100))
	}

	var rows [][]any
	for _, p := range s.Probes {
		nodes, N, err := m.Locate(p.Point)
		if err != nil {
			return res, fmt.Errorf("probe %s: %w", p.Name, err)
		}
		var u vec
		st := make([]float64, 6)
		for i, n := range nodes {
			u = add(u, scale(U[n], N[i]))
			for k := range st {
				st[k] += N[i] * stress[n][k]
			}
		}
		row := []any{p.Name}
		for k, a := range []string{"x", "y", "z"} {
			res.Set(p.Name+"_u"+a, op.M(u[k], "mm", "displacement along "+a+" at the probe"))
			row = append(row, u[k])
		}
		for k, a := range []string{"xx", "yy", "zz", "xy", "yz", "xz"} {
			res.Set(p.Name+"_s"+a, op.M(st[k], "MPa", "stress "+a+" at the probe"))
			row = append(row, st[k])
		}
		res.Set(p.Name+"_von_mises", op.M(vonMises(st), "MPa", "von Mises stress at the probe"))
		rows = append(rows, append(row, vonMises(st)))
	}
	res.Views = append([]op.View{m.view("Stress and displacement", U, op.Scalar{Name: "von Mises stress", Unit: "MPa", Values: vm}, op.Scalar{Name: "Displacement", Unit: "mm", Values: mag})}, res.Views...)
	if len(rows) > 0 {
		cols := []op.Column{{Name: "probe"}}
		for _, c := range []string{"ux", "uy", "uz"} {
			cols = append(cols, op.Column{Name: c, Unit: "mm"})
		}
		for _, c := range []string{"sxx", "syy", "szz", "sxy", "syz", "sxz", "von Mises"} {
			cols = append(cols, op.Column{Name: c, Unit: "MPa"})
		}
		res.Add(op.TableView("Probes", cols, rows))
	}
	res.Assumptions = append(res.Assumptions, fmt.Sprintf("%s: E = %g MPa, Poisson's ratio %g.", mat.Name, mat.Youngs, mat.Poisson))
	return res, nil
}

// fixed reports whether the held directions stop all six rigid motions.
func (m *Mesh) fixed(held map[[2]int]bool) bool {
	c, L := scale(add(m.Min, m.Max), 0.5), norm(sub(m.Max, m.Min))
	G := make([][]float64, 6)
	for i := range G {
		G[i] = make([]float64, 6)
	}
	for h := range held {
		var e vec
		e[h[1]] = 1
		t := cross(scale(sub(m.Nodes[h[0]], c), 1/L), e)
		row := []float64{e[0], e[1], e[2], t[0], t[1], t[2]}
		for i := range 6 {
			for j := range 6 {
				G[i][j] += row[i] * row[j]
			}
		}
	}
	val, _ := eigen(G)
	return val[0] > 1e-9*val[5]
}

// grid answers "is any of these points closer than r" quickly.
type grid struct {
	r     float64
	cells map[[3]int][]vec
}

func newGrid(pts []vec, r float64) *grid {
	g := &grid{r: r, cells: map[[3]int][]vec{}}
	for _, p := range pts {
		c := g.cell(p)
		g.cells[c] = append(g.cells[c], p)
	}
	return g
}

func (g *grid) cell(p vec) (c [3]int) {
	for k := range 3 {
		c[k] = int(math.Floor(p[k] / g.r))
	}
	return
}

func (g *grid) within(p vec) bool {
	c := g.cell(p)
	for x := -1; x <= 1; x++ {
		for y := -1; y <= 1; y++ {
			for z := -1; z <= 1; z++ {
				for _, q := range g.cells[[3]int{c[0] + x, c[1] + y, c[2] + z}] {
					if norm(sub(p, q)) <= g.r {
						return true
					}
				}
			}
		}
	}
	return false
}
