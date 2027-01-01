package cfd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func folder(title string) *schema.Schema {
	return &schema.Schema{Type: schema.String, Title: title, Format: schema.Dir}
}

var caseSpec = op.Spec{
	ID: "cfd.case", Domain: domain, Title: "Run an OpenFOAM case",
	Summary: "Runs a case folder from the project on one processor: mesh, mesh check, solver, residuals, boundary view and VTK. The case can contain code, so agents need approval.",
	Risk:    op.Code,
	Needs:   []string{toolID},
	Timeout: 12 * time.Hour,
	Params: schema.Obj(
		schema.R("case", folder("Case folder").Doc("folder with system, constant and 0 (or 0.orig); it is copied into the run")),
		schema.F("mesh", schema.Pick("Mesh", "auto", "blockMesh", "existing").Doc("auto runs blockMesh when the case has a blockMeshDict and no mesh")),
		schema.F("prepare", schema.ArrayOf("Programs to run before the solver", schema.Str("Program")).Doc("OpenFOAM program names without arguments, in order, such as setFields or topoSet").Adv()),
		schema.F("solver", schema.Str("Solver").Doc("default: the application entry of system/controlDict")),
		schema.F("allow_dynamic_code", schema.Bool("Allow #codeStream and system calls").With(false).Doc("off sets OpenFOAM's allowSystemOperations switch to 0; the sandbox, not this switch, is what contains a case").Adv()),
		schema.F("vtk", schema.Bool("Export VTK").With(true).Adv()),
	),
	Metrics: []op.MetricDoc{
		{Name: "cells", Description: "cells in the mesh"},
		{Name: "mesh_failures", Description: "failed checkMesh checks"},
		{Name: "max_non_orthogonality", Unit: "deg", Description: "from checkMesh"},
		{Name: "max_skewness", Description: "from checkMesh"},
		{Name: "steps", Description: "time steps or iterations"},
		{Name: "end_time", Description: "last time (iteration number for steady solvers)"},
		{Name: "converged", Description: "1 when the solver reported that its own residual control was met"},
		{Name: "final_residual", Description: "largest initial residual of the last step"},
		{Name: "continuity_error", Description: "sum of local continuity errors, as printed by the solver"},
		{Name: "courant_max", Description: "last largest Courant number, when printed"},
	},
	Assumptions: []string{"The physics, mesh quality and boundary conditions are those of the case; finishing without an error does not make a result correct."},
}

var (
	commentRe = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	entryRe   = func(k string) *regexp.Regexp { return regexp.MustCompile(`(?m)(?:^|[;\s])` + k + `\s+([^\s;]+)\s*;`) }
	appRe     = entryRe("application")
	moduleRe  = entryRe("solver")
	endRe     = entryRe("endTime")
)

func runCase(ctx context.Context, env *op.Env) (*op.Result, error) {
	t, err := env.Tool(toolID)
	if err != nil {
		return nil, err
	}
	dir, err := safepath.Clean(env.Str("case"))
	if err != nil {
		return nil, err
	}
	raw, err := env.Read(path.Join(dir, "system", "controlDict"), 1<<20)
	if err != nil {
		return nil, fmt.Errorf("%s is not an OpenFOAM case: it has no readable system/controlDict", dir)
	}
	control := commentRe.ReplaceAllString(string(raw), " ")
	entry := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(control); m != nil {
			return strings.Trim(m[1], `"`)
		}
		return ""
	}
	solver := env.Str("solver")
	var args []string
	if solver == "" {
		solver = entry(appRe)
	}
	if (solver == "" || solver == "foamRun") && entry(moduleRe) != "" {
		solver = "foamRun" // openfoam.org 11 and newer; it reads the solver entry itself
	}
	if solver == "" {
		return nil, errors.New("system/controlDict names no application; set the solver parameter")
	}
	solverPath, err := installed(t, solver)
	if err != nil {
		return nil, err
	}
	var prepare []string
	if err := env.Decode("prepare", &prepare); err != nil {
		return nil, err
	}
	var steps []string
	for _, p := range prepare {
		abs, err := installed(t, p)
		if err != nil {
			return nil, err
		}
		steps = append(steps, abs)
	}
	if !env.Bool("allow_dynamic_code") {
		if err := denySystemCalls(env); err != nil {
			return nil, err
		}
	}
	res := &op.Result{Warnings: versionWarning(t)}
	fail := func(l *solverLog, err error) (*op.Result, error) {
		if l != nil && l.fatal != nil {
			res.Diagnostics = append(res.Diagnostics, *l.fatal)
		}
		return res, err
	}
	if !exists(env, path.Join(dir, "0")) && exists(env, path.Join(dir, "0.orig")) {
		if err := copyFolder(env, path.Join(dir, "0.orig"), path.Join(dir, "0")); err != nil {
			return nil, err
		}
	}

	// Mesh.
	env.Report(0, "meshing")
	hasMesh := exists(env, path.Join(dir, "constant", "polyMesh", "points")) || exists(env, path.Join(dir, "constant", "polyMesh", "points.gz"))
	build := env.Str("mesh") == "blockMesh"
	if env.Str("mesh") == "auto" && !hasMesh {
		build = exists(env, path.Join(dir, "system", "blockMeshDict")) || exists(env, path.Join(dir, "constant", "polyMesh", "blockMeshDict"))
		if !build {
			return nil, errors.New("the case has no mesh and no blockMeshDict; put a mesh in constant/polyMesh")
		}
	}
	if build {
		l := &solverLog{}
		if err := step(ctx, env, t, dir, t.Path, l, caseArgs(dir)...); err != nil {
			return fail(l, err)
		}
	}
	check, err := checkMesh(ctx, env, t, dir)
	if err != nil {
		if check != nil {
			return fail(&check.solverLog, err)
		}
		return nil, err
	}
	res.Set("cells", op.M(float64(check.cells), "", "cells in the mesh"))
	res.Set("mesh_failures", op.M(float64(check.failed), "", "failed checkMesh checks"))
	res.Set("max_non_orthogonality", op.M(check.nonOrtho, "deg", "from checkMesh"))
	res.Set("max_skewness", op.M(check.skew, "", "from checkMesh"))
	for _, p := range check.problems {
		res.Warnings = append(res.Warnings, "mesh: "+p)
	}
	res.Add(check.table())
	for _, p := range steps {
		l := &solverLog{}
		if err := step(ctx, env, t, dir, p, l, caseArgs(dir)...); err != nil {
			return fail(l, err)
		}
	}

	// Solve.
	end, _ := strconv.ParseFloat(entry(endRe), 64)
	log := &solverLog{onTime: func(l *solverLog) {
		frac := 0.0
		if end > 0 {
			frac = l.time / end
		}
		env.Report(0.02+0.9*min(1, frac), fmt.Sprintf("time %g of %g, residual %.2g", l.time, end, l.residual()))
	}}
	err = step(ctx, env, t, dir, solverPath, log, append(args, caseArgs(dir)...)...)
	if log.steps > 0 {
		if len(log.hist) > 1 {
			res.Add(log.view("time", "s"), log.continuityView("time", "s"))
			for i := len(res.Views) - 2; i < len(res.Views); i++ {
				res.Views[i].Plot.X = op.Axis{Label: "time (iteration for steady solvers)"}
			}
		}
		res.Set("steps", op.M(float64(log.steps), "", "time steps or iterations"))
		res.Set("end_time", op.M(log.time, "", "last time (iteration number for steady solvers)"))
		flag := 0.0
		if log.converged {
			flag = 1
		}
		res.Set("converged", op.M(flag, "", "1 when the solver reported that its residual control was met"))
		if r := log.residual(); finite(r) {
			res.Set("final_residual", op.M(r, "", "largest initial residual of the last step"))
		}
		if log.cont > 0 {
			res.Set("continuity_error", op.M(log.cont, "", "sum of local continuity errors"))
		}
		if log.courant > 0 {
			res.Set("courant_max", op.M(log.courant, "", "last largest Courant number"))
		}
	}
	if err != nil {
		return fail(log, err)
	}
	if log.bad {
		return res, fmt.Errorf("the solution diverged: a residual is not a finite number at time %g", log.time)
	}
	if log.warnings > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s printed %d warnings; see the log", solver, log.warnings))
	}
	if !log.ended {
		res.Warnings = append(res.Warnings, solver+" ended without its usual End line; check the log")
	}

	env.Report(0.94, "reading results")
	if last, err := newest(env, dir); err != nil {
		res.Warnings = append(res.Warnings, "the solver wrote no result folder, so there is nothing to show; check writeInterval in controlDict")
	} else if err := boundaryView(env, dir, last, res); err != nil {
		res.Warnings = append(res.Warnings, "no picture of the result: "+err.Error())
	}
	if env.Bool("vtk") {
		if err := exportVTK(ctx, env, t, dir); err != nil {
			if ctx.Err() != nil {
				return res, err
			}
			res.Warnings = append(res.Warnings, "VTK export failed: "+err.Error())
		}
	}
	return res, nil
}

func installed(t *tools.Tool, name string) (string, error) {
	p := program(t, name)
	if p == "" {
		return "", fmt.Errorf("%q is not a program of the installed OpenFOAM (%s)", name, t.Version)
	}
	return p, nil
}

func copyFolder(env *op.Env, from, to string) error {
	src, err := safepath.Resolve(env.Work, from, false)
	if err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		b, err := safepath.ReadRegular(p, maxFoamFile)
		if err != nil {
			return err
		}
		_, err = env.Write(path.Join(to, filepath.ToSlash(rel)), b)
		return err
	})
}

const maxTriangles = 150_000

// boundaryView draws the outside of the mesh coloured by the speed and
// pressure of the cells next to it. In a two-dimensional case the front and
// back patches show the whole flow.
func boundaryView(env *op.Env, dir, last string, res *op.Result) error {
	m, err := readMesh(env, dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("the mesh is compressed, decomposed or moved; open the VTK files instead")
		}
		return err
	}
	triangles := 0
	for _, f := range m.faces[len(m.neigh):] {
		triangles += max(0, len(f)-2)
	}
	if triangles > maxTriangles {
		return fmt.Errorf("the boundary has %d triangles, too many to draw here; open the VTK files instead", triangles)
	}
	type column struct {
		name, unit string
		cell       []float64
	}
	var cols []column
	if u, err := readField(env, path.Join(dir, last, "U"), 3, m.cells); err == nil {
		s := make([]float64, m.cells)
		for i := range s {
			s[i] = math.Sqrt(u[3*i]*u[3*i] + u[3*i+1]*u[3*i+1] + u[3*i+2]*u[3*i+2])
		}
		cols = append(cols, column{"speed", "m/s", s})
	}
	for _, name := range []string{"p", "T"} {
		unit := map[string]string{"T": "K"}[name]
		if name == "p" {
			unit = pressureUnit(env, path.Join(dir, last, "p"))
		}
		if v, err := readField(env, path.Join(dir, last, name), 1, m.cells); err == nil {
			cols = append(cols, column{name, unit, v})
		}
	}
	if len(cols) == 0 {
		return errors.New("no U, p or T field in ascii format at the last time")
	}
	mesh := &op.Mesh{Unit: "m"}
	for _, c := range cols {
		mesh.Scalars = append(mesh.Scalars, op.Scalar{Name: c.name, Unit: c.unit})
	}
	for f := len(m.neigh); f < len(m.faces); f++ {
		face := m.faces[f]
		if len(face) < 3 {
			continue
		}
		base := len(mesh.Positions) / 3
		for _, p := range face {
			q := m.points[p]
			mesh.Positions = append(mesh.Positions, q[0], q[1], q[2])
			for k, c := range cols {
				mesh.Scalars[k].Values = append(mesh.Scalars[k].Values, c.cell[m.owner[f]])
			}
		}
		for k := 2; k < len(face); k++ {
			mesh.Triangles = append(mesh.Triangles, base, base+k-1, base+k)
		}
	}
	mesh.Positions = short(mesh.Positions)
	for k, c := range cols {
		mesh.Scalars[k].Values = short(mesh.Scalars[k].Values)
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, v := range c.cell {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
		res.Set(c.name+"_min", op.M(lo, c.unit, "smallest cell value at the last time"))
		res.Set(c.name+"_max", op.M(hi, c.unit, "largest cell value at the last time"))
	}
	res.Add(op.View{Type: op.ViewMesh, Title: "Outer surface, coloured by the cells next to it, at time " + last, Mesh: mesh})
	return nil
}

var dimRe = regexp.MustCompile(`dimensions\s*\[\s*1\s+-1\s+-2\b`)

// pressureUnit tells real pressure from the kinematic pressure p/rho that
// incompressible solvers use.
func pressureUnit(env *op.Env, rel string) string {
	b, err := env.Read(rel, maxFoamFile)
	if err != nil {
		return ""
	}
	if dimRe.Match(b[:min(len(b), 4096)]) {
		return "Pa"
	}
	return "m^2/s^2"
}
