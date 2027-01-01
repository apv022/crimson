package fem

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Condition is one thermal boundary condition.
type Condition struct {
	Name        string
	Kind        string // temperature, heat, convection
	At          Selector
	Temperature float64 // degC, also the fluid temperature for convection
	Power       float64 // W in total, into the part
	Flux        float64 // W/m^2, into the part
	Coefficient float64 // W/(m^2 K)
}

func conditionsField() schema.Field {
	return schema.F("conditions", listOf("Boundary conditions", 50, append(append([]schema.Field{nameField("Starts the metric names."),
		schema.F("kind", schema.Pick("Kind", "temperature", "heat", "convection"))},
		selectorFields()...),
		schema.F("temperature", schema.Qty("Temperature", "degC").AtLeast(-273.15).Doc("Of the face, or of the fluid for convection.")),
		schema.F("power", schema.Qty("Total heat into the part", "W")),
		schema.F("flux", schema.Qty("Heat flux into the part", "W/m^2")),
		schema.F("coefficient", schema.Qty("Convection coefficient", "W/(m^2*K)").Pos()))...).
		With([]any{map[string]any{"kind": "temperature", "on": "side", "side": "x_min", "temperature": 100.0},
			map[string]any{"kind": "temperature", "on": "side", "side": "x_max", "temperature": 20.0}}))
}

func parseConditions(v any) ([]Condition, error) {
	var out []Condition
	seen := map[string]bool{}
	anchored := false
	for i, m := range items(v) {
		at := fmt.Sprintf("conditions[%d]", i)
		c := Condition{Temperature: num(m, "temperature"), Power: num(m, "power"), Flux: num(m, "flux"), Coefficient: num(m, "coefficient")}
		c.Kind, _ = m["kind"].(string)
		var err error
		if c.Name, err = itemName(m, "condition", i); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if seen[c.Name] {
			return nil, fmt.Errorf("two conditions are called %q", c.Name)
		}
		seen[c.Name] = true
		if c.At, err = parseSelector(m, at); err != nil {
			return nil, err
		}
		_, hasT := m["temperature"]
		switch c.Kind {
		case "temperature", "convection":
			if !hasT {
				return nil, fmt.Errorf("%s needs a temperature", at)
			}
			if c.Kind == "convection" && c.Coefficient == 0 {
				return nil, fmt.Errorf("%s needs a convection coefficient", at)
			}
			anchored = true
		case "heat":
			if (c.Power == 0) == (c.Flux == 0) {
				return nil, fmt.Errorf("%s needs either a power or a flux", at)
			}
		}
		if c.Kind != "temperature" && c.At.On == "point" && c.Power == 0 {
			return nil, fmt.Errorf("%s needs a face, not a point", at)
		}
		out = append(out, c)
	}
	if !anchored {
		return nil, errors.New("a steady temperature needs at least one fixed temperature or convection")
	}
	return out, nil
}

// Thermal is a steady heat conduction study of one part.
type Thermal struct {
	Geometry   *Geometry
	Mesh       MeshOptions
	Material   Material
	Conditions []Condition
	Generation float64 // W/m^3
	Probes     []Probe
}

// Run meshes, solves and reports. With millimetres and newtons, power is in
// mW and a conductivity in W/(m K) keeps its number.
func (s *Thermal) Run(ctx context.Context, env *op.Env) (*op.Result, error) {
	m, warnings, err := s.Geometry.Generate(ctx, env, s.Mesh)
	if err != nil {
		return nil, err
	}
	res := &op.Result{Warnings: warnings}
	m.metrics(res)
	d := &deck{}
	d.line("** Written by Crimson. Units: mm, N, tonne, s, MPa, mW, degC.")
	d.mesh(m)

	fixed := map[int]float64{}
	flux := make([]float64, len(m.Nodes))
	type wall struct {
		c     Condition
		faces []*Face
	}
	var walls []wall
	sets := map[string]string{}
	owned := map[string][]int{}
	for i, c := range s.Conditions {
		switch {
		case c.Kind == "temperature":
			nodes, err := m.NodesOf(c.At)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", c.Name, err)
			}
			var own []int
			for _, n := range nodes {
				old, dup := fixed[n]
				if dup && old != c.Temperature {
					return nil, fmt.Errorf("%s: some nodes already have another fixed temperature", c.Name)
				}
				if !dup {
					fixed[n] = c.Temperature
					own = append(own, n)
				}
			}
			if len(own) > 0 {
				set := fmt.Sprintf("T%d", i)
				sets[set], owned[set] = c.Name, own
				d.nodeSet(set, own)
			}
		case c.At.On == "point":
			nodes, err := m.NodesOf(c.At)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", c.Name, err)
			}
			flux[nodes[0]] += c.Power * 1000
			res.Warnings = append(res.Warnings, c.Name+": the temperature at a point source grows without limit as the mesh gets finer.")
		default:
			faces, err := m.Select(c.At)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", c.Name, err)
			}
			if c.Kind == "convection" {
				walls = append(walls, wall{c, faces})
				continue
			}
			area := 0.0
			for _, f := range faces {
				area += f.Area
			}
			q := c.Flux * 1e-3 // mW/mm^2
			if c.Power != 0 {
				q = c.Power * 1000 / area
			}
			for _, f := range faces {
				for _, t := range f.Tris {
					m.integrate(t, func(N []float64, _, n vec, w float64) {
						for i, node := range t.Nodes {
							flux[node] += q * norm(n) * w * N[i]
						}
					})
				}
			}
		}
	}
	d.line("*MATERIAL, NAME=PART\n*CONDUCTIVITY\n%.10g", s.Material.Conductivity)
	d.line("*SOLID SECTION, ELSET=EALL, MATERIAL=PART")
	d.line("*INITIAL CONDITIONS, TYPE=TEMPERATURE\nNALL, 20")
	d.line("*STEP\n*HEAT TRANSFER, STEADY STATE")
	if len(fixed) > 0 {
		d.line("*BOUNDARY")
		for n := range m.Nodes {
			if T, ok := fixed[n]; ok {
				d.line("%d, 11, 11, %.10g", n+1, T)
			}
		}
	}
	given := 0.0 // mW that go straight into the solid
	head := false
	for n, q := range flux {
		if q == 0 {
			continue
		}
		given += q
		if _, ok := fixed[n]; ok {
			continue
		}
		if !head {
			d.line("*CFLUX")
			head = true
		}
		d.line("%d, 11, %.12g", n+1, q)
	}
	if s.Generation != 0 {
		d.line("*DFLUX\nEALL, BF, %.10g", s.Generation*1e-6) // mW/mm^3
	}
	for _, w := range walls {
		d.line("*FILM")
		for _, f := range w.faces {
			for _, t := range f.Tris {
				d.line("%d, F%d, %.10g, %.10g", t.Tet+1, t.Side, w.c.Temperature, w.c.Coefficient*1e-3)
			}
		}
	}
	d.line("*NODE FILE\nNT\n*EL FILE\nHFL")
	for i := range s.Conditions {
		if set := fmt.Sprintf("T%d", i); sets[set] != "" {
			d.line("*NODE PRINT, NSET=%s, TOTALS=ONLY\nRFL", set)
		}
	}
	d.line("*END STEP")

	env.Report(0.35, fmt.Sprintf("solving %d nodes", len(m.Nodes)))
	if len(sets) == 0 {
		// The .dat file only exists when something is printed.
		if _, err := env.Write("job.dat", nil); err != nil {
			return nil, err
		}
	}
	blocks, totals, warn, err := solveCCX(ctx, env, d, len(m.Nodes))
	res.Warnings = append(res.Warnings, warn...)
	if err != nil {
		return res, err
	}
	nt, hfl := blocks["NDTEMP"], blocks["FLUX"]
	if nt == nil || hfl == nil {
		return res, errors.New("CalculiX finished without temperature and heat flux results")
	}
	T, q := make([]float64, len(nt)), make([]float64, len(nt))
	lo, hi, peak := math.Inf(1), math.Inf(-1), 0.0
	for i := range nt {
		T[i] = nt[i][0]
		q[i] = 1000 * norm(vec{hfl[i][0], hfl[i][1], hfl[i][2]})
		lo, hi, peak = min(lo, T[i]), max(hi, T[i]), max(peak, q[i])
	}
	res.Set("max_temperature", op.M(hi, "degC", "highest temperature"))
	res.Set("min_temperature", op.M(lo, "degC", "lowest temperature"))
	res.Set("max_heat_flux", op.M(peak, "W/m^2", "largest heat flux at a node"))

	in := given/1000 + s.Generation*m.Volume*1e-9
	size := math.Abs(in)
	add1 := func(name string, watts float64) {
		res.Set(name+"_heat", op.M(watts, "W", "heat into the part through "+name))
		in += watts
		size += math.Abs(watts)
	}
	// direct is the heat that enters each node by itself. CalculiX's RFL is the
	// whole heat at a node, so this comes off to leave what holds the temperature.
	direct := flux
	if s.Generation != 0 {
		for n, v := range m.spread() {
			direct[n] += v * s.Generation * 1e-6
		}
	}
	for _, w := range walls {
		p := 0.0
		for _, f := range w.faces {
			for _, t := range f.Tris {
				m.integrate(t, func(N []float64, _, n vec, wt float64) {
					here := 0.0
					for i, node := range t.Nodes {
						here += N[i] * T[node]
					}
					dq := w.c.Coefficient * (w.c.Temperature - here) * norm(n) * wt * 1e-6
					p += dq
					for i, node := range t.Nodes {
						direct[node] += 1000 * dq * N[i]
					}
				})
			}
		}
		add1(w.c.Name, p)
	}
	for _, t := range totals {
		set := strings.ToUpper(t.Set)
		if name := sets[set]; name != "" && len(t.Values) == 1 {
			p := t.Values[0]
			for _, n := range owned[set] {
				p -= direct[n]
			}
			add1(name, p/1000)
		}
	}
	if size > 0 {
		bal := math.Abs(in) / size
		res.Set("balance_error", op.M(bal, "", "net heat into the part, relative to all heat flows; zero in a steady state"))
		if !(bal <= brokenBalance) {
			return res, fmt.Errorf("the solver's heat flows do not balance (%.2g %% off); the results are wrong and should not be used", bal*100)
		}
		if bal > 1e-3 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("The heat flows do not balance (%.2g %%).", bal*100))
		}
	}
	var rows [][]any
	for _, p := range s.Probes {
		nodes, N, err := m.Locate(p.Point)
		if err != nil {
			return res, fmt.Errorf("probe %s: %w", p.Name, err)
		}
		v := 0.0
		for i, n := range nodes {
			v += N[i] * T[n]
		}
		res.Set(p.Name+"_temperature", op.M(v, "degC", "temperature at the probe"))
		rows = append(rows, []any{p.Name, v})
	}
	res.Views = append([]op.View{m.view("Temperature", nil, op.Scalar{Name: "Temperature", Unit: "degC", Values: T}, op.Scalar{Name: "Heat flux", Unit: "W/m^2", Values: q})}, res.Views...)
	if len(rows) > 0 {
		res.Add(op.TableView("Probes", []op.Column{{Name: "probe"}, {Name: "temperature", Unit: "degC"}}, rows))
	}
	res.Assumptions = append(res.Assumptions, fmt.Sprintf("%s: conductivity %g W/(m K).", s.Material.Name, s.Material.Conductivity))
	return res, nil
}
