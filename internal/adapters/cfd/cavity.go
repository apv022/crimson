package cfd

import (
	"context"
	"fmt"
	"math"
	"os"
	"path"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

var cavitySpec = op.Spec{
	ID: "cfd.cavity", Domain: domain, Title: "Lid-driven cavity",
	Summary: "Laminar flow in a square box whose lid slides, solved with OpenFOAM and compared with Ghia, Ghia and Shin (1982) at Re 100, 400 and 1000.",
	Needs:   []string{toolID},
	Timeout: 2 * time.Hour,
	Params: schema.Obj(
		schema.F("re", schema.Num("Reynolds number").Range(1, 5000).With(100.0).Doc("lid speed x side / kinematic viscosity; benchmark data exist for 100, 400 and 1000")),
		schema.F("cells", schema.Int("Cells per side").Range(8, 256).With(64.0).Doc("uniform square cells")),
		schema.F("method", schema.Pick("Method", "steady", "transient").Doc("steady iterates to the steady solution (simpleFoam); transient follows the start-up from rest (icoFoam)")),
		schema.F("tolerance", schema.Num("Convergence tolerance").Range(1e-10, 1e-2).With(1e-6).Doc("steady: stop when the initial residuals of U and p are below this; transient: stop when no velocity changes by more than this fraction of the lid speed per unit of time L/U")),
		schema.F("max_iterations", schema.Int("Largest number of iterations").Range(10, 100000).With(10000.0).Doc("steady method").Adv()),
		schema.F("end_time", schema.Num("End time (in L/U)").Range(1, 2000).With(100.0).Doc("transient method: stop here even when the flow still changes; one unit is the time the lid takes to travel one side")),
		schema.F("courant", schema.Num("Courant number").Range(0.05, 1).With(0.5).Doc("transient method: lid speed x time step / cell size").Adv()),
		schema.F("scheme", schema.Pick("Convection scheme", "linear", "linearUpwind", "upwind").Doc(schemeDoc).Adv()),
		schema.F("side", schema.Qty("Side length", "m").Pos().With("1 m").Adv()),
		schema.F("speed", schema.Qty("Lid speed", "m/s").Pos().With("1 m/s").Adv()),
		schema.F("density", schema.Qty("Density", "kg/m^3").Pos().With("1 kg/m^3").Doc("only scales the reported pressure").Adv()),
		schema.F("vtk", schema.Bool("Export VTK").With(true).Adv()),
	),
	Metrics: []op.MetricDoc{
		{Name: "converged", Description: "1 when the tolerance was reached"},
		{Name: "iterations", Description: "solver iterations or time steps"},
		{Name: "final_residual", Description: "largest initial residual of the last iteration or step"},
		{Name: "continuity_error", Description: "largest net flow out of a cell / (lid speed x cell face)"},
		{Name: "psi_min", Description: "streamfunction at the centre of the main vortex / (U L)"},
		{Name: "vortex_x", Description: "main vortex centre / L"}, {Name: "vortex_y", Description: "main vortex centre / L"},
		{Name: "psi_max", Description: "largest streamfunction / (U L): strength of the strongest corner vortex"},
		{Name: "u_min", Description: "smallest u / U on the vertical centreline"},
		{Name: "v_min", Description: "smallest v / U on the horizontal centreline"},
		{Name: "v_max", Description: "largest v / U on the horizontal centreline"},
		{Name: "ghia_u_rms", Description: "RMS difference of u / U from Ghia et al., Table I (Re 100, 400, 1000 only)"},
		{Name: "ghia_u_max", Description: "largest such difference"},
		{Name: "ghia_v_rms", Description: "RMS difference of v / U from Ghia et al., Table II"},
		{Name: "ghia_v_max", Description: "largest such difference"},
		{Name: "end_time", Description: "transient method: time reached, in L/U"},
		{Name: "courant_max", Description: "transient method: largest cell Courant number"},
	},
	Assumptions: []string{
		"Incompressible, Newtonian, laminar and two-dimensional. A real cavity with end walls is three-dimensional.",
		"The lid speed jumps to zero at the top corners, where the exact pressure is unbounded; pressure there depends on the mesh.",
	},
}

func runCavity(ctx context.Context, env *op.Env) (*op.Result, error) {
	t, err := env.Tool(toolID)
	if err != nil {
		return nil, err
	}
	const dir = "case"
	re, n := env.Float("re"), env.Int("cells")
	L, U := env.Float("side"), env.Float("speed")
	d := deck{
		width: L, height: L, nx: n, ny: n, nu: U * L / re,
		scheme: env.Str("scheme"), tolerance: env.Float("tolerance"), iterations: env.Int("max_iterations"),
		transient: env.Str("method") == "transient",
		patches:   "    lid { type wall; faces ( (3 7 6 2) ); }\n    walls { type wall; faces ( (0 4 7 3) (2 6 5 1) (1 5 4 0) ); }\n",
		u:         "    lid { type fixedValue; value uniform (" + num(U) + " 0 0); }\n    walls { type noSlip; }\n",
		p:         "    lid { type zeroGradient; }\n    walls { type zeroGradient; }\n",
	}
	icoFoam := program(t, "icoFoam")
	if d.transient && (foundation(t) || icoFoam == "") {
		return nil, fmt.Errorf("the transient method needs icoFoam, which this OpenFOAM (%s) does not offer; use the steady method", t.Version)
	}
	if err := denySystemCalls(env); err != nil {
		return nil, err
	}
	if err := d.write(env, dir); err != nil {
		return nil, err
	}
	mesh, check, err := d.mesh(ctx, env, t, dir)
	if err != nil {
		return nil, err
	}
	g := &grid{nx: n, ny: n, dx: L / float64(n), dy: L / float64(n), dz: d.depth()}
	res := &op.Result{Warnings: versionWarning(t)}
	var log *solverLog
	var approach []op.View
	xLabel, xUnit := "iteration", ""
	converged := false
	if d.transient {
		xLabel, xUnit = "time", "s"
		log, converged, approach, err = startUp(ctx, env, t, d, dir, icoFoam, mesh, g, res)
	} else if log, err = d.steady(ctx, env, t, dir); err == nil {
		converged = log.converged
		var last string
		if last, err = newest(env, dir); err == nil {
			err = g.load(env, dir, mesh, last)
		}
	}
	if err != nil {
		if log != nil {
			if log.fatal != nil {
				res.Diagnostics = append(res.Diagnostics, *log.fatal)
			}
			if len(log.hist) > 1 {
				res.Add(log.view(xLabel, xUnit))
			}
		}
		return res, err
	}
	env.Report(0.96, "reading results")

	flag := 0.0
	if converged {
		flag = 1
	} else {
		res.Warnings = append(res.Warnings, "the solution did not reach the convergence tolerance; allow more iterations or time")
	}
	res.Set("converged", op.M(flag, "", "1 when the tolerance was reached"))
	res.Set("iterations", op.M(float64(log.steps), "", "solver iterations or time steps"))
	res.Set("final_residual", op.M(log.residual(), "", "largest initial residual of the last iteration or step"))
	res.Set("continuity_error", op.M(g.imbalance/(U*g.dy*g.dz), "", "largest net flow out of a cell / (lid speed x cell face)"))

	psi := scaled(g.psi, 1/(U*L))
	min0, max0 := 0, 0
	for i, v := range psi {
		if v < psi[min0] {
			min0 = i
		}
		if v > psi[max0] {
			max0 = i
		}
	}
	vi, vj := min0%(n+1), min0/(n+1)
	corner := make([]float64, n+1) // corner coordinates / L
	alongX, alongY := make([]float64, n+1), make([]float64, n+1)
	for i := range corner {
		corner[i] = float64(i) / float64(n)
		alongX[i], alongY[i] = psi[i+(n+1)*vj], psi[vi+(n+1)*i]
	}
	vx, px := extreme(corner, alongX, 1)
	vy, py := extreme(corner, alongY, 1)
	res.Set("psi_min", op.M(px+py-psi[min0], "", "streamfunction at the centre of the main vortex / (U L)"))
	res.Set("vortex_x", op.M(vx, "", "main vortex centre / L"))
	res.Set("vortex_y", op.M(vy, "", "main vortex centre / L"))
	res.Set("psi_max", op.M(psi[max0], "", "largest streamfunction / (U L)"))

	y, u := g.column(L/2, 0, U)
	x, v := g.row(L / 2)
	y, u, x, v = scaled(y, 1/L), scaled(u, 1/U), scaled(x, 1/L), scaled(v, 1/U)
	_, uMin := extreme(y, u, 1)
	_, vMin := extreme(x, v, 1)
	_, vMax := extreme(x, v, -1)
	res.Set("u_min", op.M(uMin, "", "smallest u / U on the vertical centreline"))
	res.Set("v_min", op.M(vMin, "", "smallest v / U on the horizontal centreline"))
	res.Set("v_max", op.M(vMax, "", "largest v / U on the horizontal centreline"))

	pressure := scaled(g.p, env.Float("density"))
	res.Add(
		g.field("Speed and velocity", "speed", "m/s", g.speed(), true),
		g.field("Pressure", "pressure", "Pa", pressure, false),
		g.field("Streamfunction", "streamfunction", "m^2/s", g.psi, false),
	)
	uPlot := op.PlotView("u on the vertical centreline", "y / L", "", "u / U", "", op.Line("OpenFOAM", y, u))
	vPlot := op.PlotView("v on the horizontal centreline", "x / L", "", "v / U", "", op.Line("OpenFOAM", x, v))
	if ref, ok := referenceFor(re); ok {
		compare(res, ref, y, u, x, v, &uPlot, &vPlot)
	} else {
		res.Warnings = append(res.Warnings, fmt.Sprintf("there is no benchmark data for Re = %g, so the result is not compared with anything; use 100, 400 or 1000 to check the method", re))
	}
	res.Add(uPlot, vPlot, log.view(xLabel, xUnit), log.continuityView(xLabel, xUnit))
	res.Add(approach...)
	res.Add(check.table())
	if err := csvFile(env, "centreline-u.csv", []string{"y/L", "u/U"}, y, u); err != nil {
		return nil, err
	}
	if err := csvFile(env, "centreline-v.csv", []string{"x/L", "v/U"}, x, v); err != nil {
		return nil, err
	}
	if env.Bool("vtk") {
		if err := exportVTK(ctx, env, t, dir); err != nil {
			return res, err
		}
	}
	return res, nil
}

// compare adds the benchmark points, the error metrics and tables.
func compare(res *op.Result, ref cavityReference, y, u, x, v []float64, uPlot, vPlot *op.View) {
	points := func(xs, ys []float64) op.Series {
		var px, py []float64
		for i := range xs {
			if !math.IsNaN(ys[i]) {
				px, py = append(px, xs[i]), append(py, ys[i])
			}
		}
		s := op.Line("Ghia, Ghia and Shin (1982)", px, py)
		s.Style = "points"
		return s
	}
	uPlot.Plot.Series = append(uPlot.Plot.Series, points(ghiaY, ref.u))
	vPlot.Plot.Series = append(vPlot.Plot.Series, points(ghiaX, ref.v))
	uRMS, uMax, uAt := deviation(y, u, ghiaY, ref.u)
	vRMS, vMax, vAt := deviation(x, v, ghiaX, ref.v)
	res.Set("ghia_u_rms", op.M(uRMS, "", "RMS difference of u / U from Ghia et al. (1982), Table I"))
	res.Set("ghia_u_max", op.M(uMax, "", "largest difference of u / U from Ghia et al. (1982), Table I"))
	res.Set("ghia_v_rms", op.M(vRMS, "", "RMS difference of v / U from Ghia et al. (1982), Table II"))
	res.Set("ghia_v_max", op.M(vMax, "", "largest difference of v / U from Ghia et al. (1982), Table II"))

	table := func(title, coord, vel string, xs, want, got []float64) op.View {
		var rows [][]any
		for i := range xs {
			if math.IsNaN(want[i]) {
				rows = append(rows, []any{xs[i], misprint, got[i], "left out: apparent misprint"})
				continue
			}
			rows = append(rows, []any{xs[i], want[i], got[i], got[i] - want[i]})
		}
		return op.TableView(title, []op.Column{{Name: coord}, {Name: vel + " Ghia et al."}, {Name: vel + " OpenFOAM"}, {Name: "difference"}}, rows)
	}
	m := func(name string) float64 { return float64(res.Metrics[name].Value) }
	res.Add(op.TableView("Benchmark comparison", []op.Column{{Name: "quantity"}, {Name: "OpenFOAM"}, {Name: "Ghia et al. (1982)"}, {Name: "Marchi et al. (2009)"}}, [][]any{
		{"streamfunction at the vortex centre / (U L)", m("psi_min"), ref.psi, ref.marchi.psi},
		{"vortex centre x / L", m("vortex_x"), ref.x, ""},
		{"vortex centre y / L", m("vortex_y"), ref.y, ""},
		{"smallest u / U, vertical centreline", m("u_min"), smallest(ref.u, 1), ref.marchi.u},
		{"smallest v / U, horizontal centreline", m("v_min"), smallest(ref.v, 1), ref.marchi.v},
		{"largest v / U, horizontal centreline", m("v_max"), smallest(ref.v, -1), ref.marchi.vmax},
	}), table("Ghia Table I: u", "y / L", "u / U", ghiaY, ref.u, uAt), table("Ghia Table II: v", "x / L", "v / U", ghiaX, ref.v, vAt))
}

func smallest(list []float64, sign float64) float64 {
	best := math.Inf(1)
	for _, v := range list {
		if sign*v < best {
			best = sign * v
		}
	}
	return sign * best
}

// startUp follows the flow from rest. icoFoam cannot stop on a steady state,
// so it runs one time unit L/U per call, continuing from its own files, and
// the change over that unit decides whether to go on.
func startUp(ctx context.Context, env *op.Env, t *tools.Tool, d deck, dir, solver string, mesh *polyMesh, g *grid, res *op.Result) (*solverLog, bool, []op.View, error) {
	U, L := env.Float("speed"), env.Float("side")
	unit := L / U
	steps := int(math.Ceil(float64(d.nx)/env.Float("courant") - 1e-9))
	dt := unit / float64(steps)
	units := int(math.Ceil(env.Float("end_time")))
	log := &solverLog{}
	var at, rate, psi []float64
	old := make([]float64, 2*d.nx*d.ny)
	worstCo := 0.0
	converged := false
	done := 0
	for k := 1; k <= units && !converged; k++ {
		end := float64(k) * unit
		if _, err := env.Write(path.Join(dir, "system", "controlDict"), foamFile("dictionary", "controlDict", d.control(end, dt, steps, steps))); err != nil {
			return log, false, nil, err
		}
		before, err := times(env, dir)
		if err != nil {
			return log, false, nil, err
		}
		log.ended = false
		if err := step(ctx, env, t, dir, solver, log, caseArgs(dir)...); err != nil {
			return log, false, nil, err
		}
		if log.bad || !log.ended {
			return log, false, nil, fmt.Errorf("the solution diverged at time %g s", log.time)
		}
		last, err := newest(env, dir)
		if err != nil {
			return log, false, nil, err
		}
		if err := g.load(env, dir, mesh, last); err != nil {
			return log, false, nil, err
		}
		for _, name := range before { // keep the initial and newest fields only
			if name == "0" || name == last {
				continue
			}
			p, err := safepath.Resolve(env.Work, path.Join(dir, name), false)
			if err != nil {
				return log, false, nil, err
			}
			if err := os.RemoveAll(p); err != nil {
				return log, false, nil, err
			}
		}
		change := 0.0
		low := 0.0
		for i := range g.u {
			change = math.Max(change, math.Max(math.Abs(g.u[i]-old[2*i]), math.Abs(g.v[i]-old[2*i+1]))/U)
			old[2*i], old[2*i+1] = g.u[i], g.v[i]
		}
		for _, v := range g.psi {
			low = math.Min(low, v)
		}
		worstCo = math.Max(worstCo, log.courant)
		at, rate, psi = append(at, end), append(rate, change), append(psi, low/(U*L))
		converged = change < d.tolerance
		done = k
		frac := math.Max(float64(k)/float64(units), math.Log(math.Min(1, change))/math.Log(d.tolerance))
		env.Report(0.02+0.93*math.Min(1, frac), fmt.Sprintf("time %d L/U, change %.2g per L/U", k, change))
	}
	res.Set("end_time", op.M(float64(done), "", "time reached, in L/U"))
	res.Set("courant_max", op.M(worstCo, "", "largest cell Courant number"))
	change := op.PlotView("Approach to the steady state", "time", "s", "largest velocity change / U per L/U", "", op.Line("change", at, rate))
	change.Plot.Y.Log = true
	return log, converged, []op.View{change, op.PlotView("Vortex strength over time", "time", "s", "smallest streamfunction / (U L)", "", op.Line("psi_min", at, psi))}, nil
}
