package cfd

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

var channelSpec = op.Spec{
	ID: "cfd.channel", Domain: domain, Title: "Flow between parallel plates",
	Summary: "Laminar flow in a plane channel (Poiseuille flow), solved with OpenFOAM and compared with the exact profile and pressure drop.",
	Needs:   []string{toolID},
	Timeout: 2 * time.Hour,
	Params: schema.Obj(
		schema.F("height", schema.Qty("Gap between the plates", "m").Pos().With("1 mm")),
		schema.F("speed", schema.Qty("Mean speed", "m/s").Pos().With("20 mm/s")),
		schema.F("viscosity", schema.Qty("Kinematic viscosity", "m^2/s").Pos().With("1e-6 m^2/s").Doc("water at 20 degC is about 1e-6 m^2/s")),
		schema.F("density", schema.Qty("Density", "kg/m^3").Pos().With("1000 kg/m^3")),
		schema.F("length_ratio", schema.Num("Length / gap").Range(2, 200).With(10.0)),
		schema.F("inlet", schema.Pick("Inlet profile", "uniform", "developed").Doc("uniform enters as a plug and develops; developed enters with the exact parabola")),
		schema.F("cells", schema.Int("Cells across the gap").Range(4, 200).With(20.0)),
		schema.F("aspect", schema.Num("Cell length / cell height").Range(0.25, 20).With(4.0).Adv()),
		schema.F("tolerance", schema.Num("Convergence tolerance").Range(1e-10, 1e-2).With(1e-7).Doc("stop when the initial residuals of U and p are below this")),
		schema.F("max_iterations", schema.Int("Largest number of iterations").Range(10, 100000).With(10000.0).Adv()),
		schema.F("scheme", schema.Pick("Convection scheme", "linear", "linearUpwind", "upwind").Doc(schemeDoc).Adv()),
		schema.F("vtk", schema.Bool("Export VTK").With(true).Adv()),
	),
	Metrics: []op.MetricDoc{
		{Name: "converged", Description: "1 when the tolerance was reached"},
		{Name: "iterations", Description: "solver iterations"},
		{Name: "final_residual", Description: "largest initial residual of the last iteration"},
		{Name: "continuity_error", Description: "largest net flow out of a cell / (mean speed x cell face)"},
		{Name: "reynolds", Description: "mean speed x gap / kinematic viscosity"},
		{Name: "pressure_gradient", Unit: "Pa/m", Description: "pressure drop per length over the second half"},
		{Name: "pressure_gradient_exact", Unit: "Pa/m", Description: "12 x dynamic viscosity x mean speed / gap^2"},
		{Name: "pressure_gradient_error", Description: "relative difference between the two"},
		{Name: "friction", Description: "Darcy friction factor x Reynolds number on the hydraulic diameter 2 x gap; 96 for developed flow"},
		{Name: "peak_ratio", Description: "speed on the centreline at the outlet / mean speed; 1.5 for developed flow"},
		{Name: "profile_rms", Description: "RMS difference of the outlet profile from the exact parabola / mean speed"},
		{Name: "entrance_length", Description: "uniform inlet: distance / gap at which the centreline reaches 99 % of its developed speed"},
	},
	Assumptions: []string{
		"Incompressible, Newtonian and laminar flow between plates that are wide compared with the gap.",
		"The exact solution holds only where the flow is fully developed, away from the inlet.",
	},
}

func runChannel(ctx context.Context, env *op.Env) (*op.Result, error) {
	t, err := env.Tool(toolID)
	if err != nil {
		return nil, err
	}
	const dir = "case"
	H, U, nu, rho := env.Float("height"), env.Float("speed"), env.Float("viscosity"), env.Float("density")
	ny := env.Int("cells")
	W := H * env.Float("length_ratio")
	nx := max(8, int(math.Round(env.Float("length_ratio")*float64(ny)/env.Float("aspect"))))
	if nx*ny > 400_000 {
		return nil, fmt.Errorf("%d x %d cells is more than this operation allows (400000); use fewer or longer cells", nx, ny)
	}
	exact := func(y float64) float64 { return 6 * y * (1 - y) } // u / U at y / H

	inflow := "uniform (" + num(U) + " 0 0)"
	if env.Str("inlet") == "developed" {
		// The parabola at the face centres, scaled so that the mean is exactly
		// U. It is symmetric, so the order of the faces does not matter.
		q := make([]float64, ny)
		sum := 0.0
		for j := range q {
			q[j] = exact((float64(j) + 0.5) / float64(ny))
			sum += q[j]
		}
		var b strings.Builder
		fmt.Fprintf(&b, "nonuniform List<vector> %d\n(\n", ny)
		for _, v := range q {
			b.WriteString("(" + num(U*v*float64(ny)/sum) + " 0 0)\n")
		}
		b.WriteString(")")
		inflow = b.String()
	}
	d := deck{
		width: W, height: H, nx: nx, ny: ny, nu: nu, start: U,
		scheme: env.Str("scheme"), tolerance: env.Float("tolerance"), iterations: env.Int("max_iterations"),
		patches: "    inlet { type patch; faces ( (0 4 7 3) ); }\n    outlet { type patch; faces ( (2 6 5 1) ); }\n    walls { type wall; faces ( (3 7 6 2) (1 5 4 0) ); }\n",
		u:       "    inlet { type fixedValue; value " + inflow + "; }\n    outlet { type zeroGradient; }\n    walls { type noSlip; }\n",
		p:       "    inlet { type zeroGradient; }\n    outlet { type fixedValue; value uniform 0; }\n    walls { type zeroGradient; }\n",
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
	res := &op.Result{Warnings: versionWarning(t)}
	re := U * H / nu
	if 2*re > 2000 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("the Reynolds number on the hydraulic diameter is %.0f; real channel flow is often turbulent there, and this laminar result would not apply", 2*re))
	}
	log, err := d.steady(ctx, env, t, dir)
	g := &grid{nx: nx, ny: ny, dx: W / float64(nx), dy: H / float64(ny), dz: d.depth()}
	if err == nil {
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
				res.Add(log.view("iteration", ""))
			}
		}
		return res, err
	}
	env.Report(0.96, "reading results")
	flag := 0.0
	if log.converged {
		flag = 1
	} else {
		res.Warnings = append(res.Warnings, "the solution did not reach the convergence tolerance; allow more iterations")
	}
	res.Set("converged", op.M(flag, "", "1 when the tolerance was reached"))
	res.Set("iterations", op.M(float64(log.steps), "", "solver iterations"))
	res.Set("final_residual", op.M(log.residual(), "", "largest initial residual of the last iteration"))
	res.Set("continuity_error", op.M(g.imbalance/(U*g.dy*g.dz), "", "largest net flow out of a cell / (mean speed x cell face)"))
	res.Set("reynolds", op.M(re, "", "mean speed x gap / kinematic viscosity"))

	// Mean pressure and centreline speed along the channel.
	ys := make([]float64, ny+2)
	ys[ny+1] = 1
	for j := range ny {
		ys[j+1] = g.y(j) / H
	}
	profile := func(i int) []float64 {
		u := make([]float64, ny+2)
		for j := range ny {
			u[j+1] = g.u[g.cell(i, j)] / U
		}
		return u
	}
	xs, xr, pm, centre := make([]float64, nx), make([]float64, nx), make([]float64, nx), make([]float64, nx)
	for i := range nx {
		xs[i], xr[i] = g.x(i), g.x(i)/H
		for j := range ny {
			pm[i] += rho * g.p[g.cell(i, j)] / float64(ny)
		}
		centre[i] = lagrange(ys, profile(i), 0.5)
	}
	grad := -slope(xs[nx/2:], pm[nx/2:])
	theory := 12 * rho * nu * U / (H * H)
	res.Set("pressure_gradient", op.M(grad, "Pa/m", "pressure drop per length over the second half"))
	res.Set("pressure_gradient_exact", op.M(theory, "Pa/m", "12 x dynamic viscosity x mean speed / gap^2"))
	res.Set("pressure_gradient_error", op.M(math.Abs(grad-theory)/theory, "", "relative difference between the two"))
	res.Set("friction", op.M(96*grad/theory, "", "Darcy friction factor x Reynolds number on the hydraulic diameter"))
	res.Set("peak_ratio", op.M(centre[nx-1], "", "centreline speed at the outlet / mean speed"))
	out := profile(nx - 1)
	fine, want := make([]float64, 101), make([]float64, 101)
	for i := range fine {
		fine[i] = float64(i) / 100
		want[i] = exact(fine[i])
	}
	sum := 0.0
	for j := 1; j <= ny; j++ {
		e := out[j] - exact(ys[j])
		sum += e * e
	}
	res.Set("profile_rms", op.M(math.Sqrt(sum/float64(ny)), "", "RMS difference of the outlet profile from the parabola / mean speed"))
	if env.Str("inlet") == "uniform" {
		for i := range nx {
			if centre[i] < 0.99*1.5 {
				continue
			}
			at := xr[i]
			if i > 0 {
				at = xr[i-1] + (xr[i]-xr[i-1])*(0.99*1.5-centre[i-1])/(centre[i]-centre[i-1])
			}
			res.Set("entrance_length", op.M(at, "", "distance / gap to 99 % of the developed centreline speed"))
			break
		}
		if change := math.Abs(centre[nx-1]-centre[nx/2]) / centre[nx-1]; change > 0.005 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("the flow is still developing: the centreline speed changes by %.1f %% over the second half, so the exact developed solution does not apply; make the channel longer", 100*change))
		}
	}

	parabola := op.Line("exact parabola", fine, want)
	parabola.Style = "dashed"
	pfit := make([]float64, nx)
	for i := range pfit {
		pfit[i] = theory * (W - xs[i])
	}
	line := op.Line("exact, fully developed", xr, pfit)
	line.Style = "dashed"
	res.Add(
		g.field("Speed and velocity", "speed", "m/s", g.speed(), true),
		g.field("Pressure", "pressure", "Pa", scaled(g.p, rho), false),
		op.PlotView("Outlet velocity profile", "y / gap", "", "u / mean speed", "", op.Line("OpenFOAM", ys, out), parabola),
		op.PlotView("Pressure along the channel", "x / gap", "", "mean pressure", "Pa", op.Line("OpenFOAM", xr, pm), line),
		op.PlotView("Centreline speed", "x / gap", "", "u / mean speed", "", op.Line("OpenFOAM", xr, centre)),
		log.view("iteration", ""), log.continuityView("iteration", ""), check.table(),
	)
	if err := csvFile(env, "outlet-profile.csv", []string{"y/H", "u/U"}, ys, out); err != nil {
		return nil, err
	}
	if err := csvFile(env, "along-channel.csv", []string{"x/H", "pressure_Pa", "centre_u/U"}, xr, pm, centre); err != nil {
		return nil, err
	}
	if env.Bool("vtk") {
		if err := exportVTK(ctx, env, t, dir); err != nil {
			return res, err
		}
	}
	return res, nil
}

// slope is the least-squares slope of y(x).
func slope(x, y []float64) float64 {
	var mx, my float64
	for i := range x {
		mx += x[i] / float64(len(x))
		my += y[i] / float64(len(y))
	}
	var a, b float64
	for i := range x {
		a += (x[i] - mx) * (y[i] - my)
		b += (x[i] - mx) * (x[i] - mx)
	}
	return a / b
}
