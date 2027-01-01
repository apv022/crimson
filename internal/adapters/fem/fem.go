// Package fem runs finite element studies: Gmsh makes tetrahedral meshes and
// CalculiX solves linear static and steady thermal problems. Crimson writes
// both programs' input itself from typed parameters. Lengths are in mm,
// forces in N and stresses in MPa.
package fem

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"time"

	"github.com/apv022/crimson/internal/adapters/cad"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
)

// brokenBalance is the equilibrium error above which a solution is rejected.
const brokenBalance = 0.02

const (
	domain  = "fem"
	timeout = 2 * time.Hour
)

var meshDocs = []op.MetricDoc{
	{Name: "nodes", Description: "Mesh nodes"},
	{Name: "elements", Description: "Tetrahedra"},
	{Name: "mesh_volume", Unit: "mm^3", Description: "Volume of the elements"},
	{Name: "quality_min", Description: "Worst element shape; 1 is a regular tetrahedron (also quality_mean)"},
}

var staticDocs = append([]op.MetricDoc{
	{Name: "max_displacement", Unit: "mm", Description: "Largest total displacement"},
	{Name: "max_von_mises", Unit: "MPa", Description: "Largest von Mises stress at a node"},
	{Name: "max_von_mises_away", Unit: "MPa", Description: "The same, leaving out stress_exclusion around supports and point loads"},
	{Name: "safety_factor", Description: "Yield strength over the peak stress (the one away from supports when given)"},
	{Name: "strain_energy", Unit: "J", Description: "Half the work of the loads (not with gravity); the best metric for a convergence study"},
	{Name: "reaction_x", Unit: "N", Description: "Total support force (also reaction_y, reaction_z)"},
	{Name: "balance_error", Description: "How far loads and support forces are from equilibrium"},
	{Name: "<probe>_ux", Unit: "mm", Description: "Displacement at a probe (also _uy, _uz)"},
	{Name: "<probe>_sxx", Unit: "MPa", Description: "Stress at a probe (also _syy, _szz, _sxy, _syz, _sxz, _von_mises)"},
}, meshDocs...)

var staticAssumptions = []string{
	"Linear elastic, isotropic material; small displacements; no contact, plasticity, buckling or fatigue.",
	"Node stresses are extrapolated from the integration points and averaged between elements.",
}

func exclusionField() schema.Field {
	return schema.F("stress_exclusion", schema.Qty("Leave out stress near supports", "mm").With(0.0).Range(0, 1e6).Doc("A rigid hold makes the stress at its edge grow with every finer mesh. This leaves out that distance around supports and point loads for the safety factor."))
}

func init() {
	op.Register(op.Func{S: op.Spec{
		ID: "fem.static", Domain: domain, Title: "Stress and deflection", Timeout: timeout,
		Summary: "Linear static stress in a box, cylinder, tube or STEP part, with supports and loads placed by geometry.",
		Needs:   []string{"gmsh", "calculix"},
		Params: schema.Obj(geometryField(), materialField(), supportsField(), loadsField(), meshField(),
			probesField("Points to report displacement and stress at."), exclusionField()),
		Metrics: staticDocs, Assumptions: staticAssumptions,
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		s := &Static{Exclusion: env.Float("stress_exclusion")}
		var err error
		if s.Geometry, err = parseGeometry(env); err != nil {
			return nil, err
		}
		if s.Mesh, err = parseMesh(env.Params["mesh"]); err != nil {
			return nil, err
		}
		if s.Material, err = parseMaterial(env.Params["material"], false); err != nil {
			return nil, err
		}
		if s.Supports, err = parseSupports(env.Params["supports"]); err != nil {
			return nil, err
		}
		if s.Loads, err = parseLoads(env.Params["loads"]); err != nil {
			return nil, err
		}
		if s.Probes, err = parseProbes(env.Params["probes"]); err != nil {
			return nil, err
		}
		return s.Run(ctx, env)
	}})

	bracket := schema.Obj(cad.BracketFields()...)
	bracket.Title = "Bracket"
	op.Register(op.Func{S: op.Spec{
		ID: "fem.bracket", Domain: domain, Title: "Bracket strength", Timeout: timeout,
		Summary: "Builds the mounting bracket in FreeCAD, meshes its STEP file with Gmsh and finds stress and deflection with CalculiX. The base is bolted down and the load acts in the wall holes.",
		Needs:   []string{"freecad", "gmsh", "calculix"},
		Params: schema.Obj(
			schema.F("bracket", bracket),
			materialField(),
			schema.F("force", vec3("Load on the wall holes x, y, z", "N").With([]any{0.0, 0.0, -200.0}).Doc("Shared between the holes, spread over their walls.")),
			schema.F("held", schema.Pick("Held by", "base_holes", "base_underside").Doc("base_holes: only the hole walls are fixed, so the base can lift between them (more flexible). base_underside: the whole underside is glued down.")),
			schema.F("mesh", meshField().Schema),
			probesField("Points to report displacement and stress at."),
			schema.F("stress_exclusion", exclusionField().Schema.With(5.0)),
		),
		Metrics:     append([]op.MetricDoc{{Name: "mass", Unit: "kg", Description: "Bracket mass (and the other metrics of cad.bracket)"}}, staticDocs...),
		Assumptions: append([]string{"Bolts are not modelled: hole walls are fixed rigidly and the load is spread evenly round the wall holes."}, staticAssumptions...),
	}, F: runBracket})

	op.Register(op.Func{S: op.Spec{
		ID: "fem.thermal", Domain: domain, Title: "Steady temperature", Timeout: timeout,
		Summary: "Steady heat conduction in a box, cylinder, tube or STEP part with fixed temperatures, heat input, convection and internal heating.",
		Needs:   []string{"gmsh", "calculix"},
		Params: schema.Obj(geometryField(), materialField(), conditionsField(),
			schema.F("generation", schema.Qty("Heat made inside", "W/m^3").With(0.0)),
			meshField(), probesField("Points to report the temperature at.")),
		Metrics: append([]op.MetricDoc{
			{Name: "max_temperature", Unit: "degC", Description: "Highest temperature (also min_temperature)"},
			{Name: "max_heat_flux", Unit: "W/m^2", Description: "Largest heat flux"},
			{Name: "<condition>_heat", Unit: "W", Description: "Heat into the part through a fixed temperature or convection"},
			{Name: "<probe>_temperature", Unit: "degC", Description: "Temperature at a probe"},
			{Name: "balance_error", Description: "Net heat relative to all heat flows"},
		}, meshDocs...),
		Assumptions: []string{"Steady state; constant isotropic conductivity; no radiation. Faces without a condition are insulated."},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		s := &Thermal{Generation: env.Float("generation")}
		var err error
		if s.Geometry, err = parseGeometry(env); err != nil {
			return nil, err
		}
		if s.Mesh, err = parseMesh(env.Params["mesh"]); err != nil {
			return nil, err
		}
		if s.Material, err = parseMaterial(env.Params["material"], true); err != nil {
			return nil, err
		}
		if s.Conditions, err = parseConditions(env.Params["conditions"]); err != nil {
			return nil, err
		}
		if s.Probes, err = parseProbes(env.Params["probes"]); err != nil {
			return nil, err
		}
		return s.Run(ctx, env)
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "fem.mesh", Domain: domain, Title: "Mesh a part", Timeout: timeout,
		Summary: "Makes a tetrahedral mesh of a box, cylinder, tube or STEP part and reports its quality.",
		Needs:   []string{"gmsh"},
		Params:  schema.Obj(geometryField(), meshField()),
		Metrics: meshDocs,
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		g, err := parseGeometry(env)
		if err != nil {
			return nil, err
		}
		o, err := parseMesh(env.Params["mesh"])
		if err != nil {
			return nil, err
		}
		m, warnings, err := g.Generate(ctx, env, o)
		if err != nil {
			return nil, err
		}
		res := &op.Result{Warnings: warnings}
		m.metrics(res)
		res.Set("faces", op.M(float64(len(m.Faces)), "", "outside faces of the part"))
		res.Add(m.view("Mesh", nil), facesTable(m))
		return res, nil
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "fem.gmsh_script", Domain: domain, Title: "Run a Gmsh script", Risk: op.Code, Timeout: timeout,
		Summary: "Meshes a .geo file. The Gmsh language can start programs (SystemCall), so this runs user code.",
		Needs:   []string{"gmsh"},
		Params: schema.Obj(
			schema.R("file", schema.FilePath("Gmsh script", ".geo")),
			schema.F("dimension", schema.Pick("Mesh dimension", "3", "2")),
			schema.F("order", schema.Pick("Element order", "1", "2")),
		),
		Metrics: meshDocs,
	}, F: runScript})
}

func facesTable(m *Mesh) op.View {
	var rows [][]any
	for _, f := range m.Faces {
		if len(rows) == 500 {
			break
		}
		kind, d := "flat", any(nil)
		if c := m.cylinder(f); c != nil {
			kind, d = "round, outside", 2*c.r
			if c.concave {
				kind = "round, inside"
			}
		} else if !m.flat(f) {
			kind = "curved"
		}
		rows = append(rows, []any{f.Tag, kind, d, f.Area, f.Centroid[0], f.Centroid[1], f.Centroid[2], len(f.Tris)})
	}
	return op.TableView("Faces", []op.Column{{Name: "face"}, {Name: "kind"}, {Name: "diameter", Unit: "mm"}, {Name: "area", Unit: "mm^2"},
		{Name: "x", Unit: "mm"}, {Name: "y", Unit: "mm"}, {Name: "z", Unit: "mm"}, {Name: "triangles"}}, rows)
}

func (m *Mesh) flat(f *Face) bool {
	var sum vec
	for _, t := range f.Tris {
		m.integrate(t, func(_ []float64, _, n vec, w float64) { sum = add(sum, scale(n, w)) })
	}
	return math.Abs(norm(sum)-f.Area) < 1e-9*f.Area
}

func runBracket(ctx context.Context, env *op.Env) (*op.Result, error) {
	p, _ := env.Params["bracket"].(map[string]any)
	b, err := cad.NewBracket(p)
	if err != nil {
		return nil, fmt.Errorf("bracket: %w", err)
	}
	if len(b.WallCenters) == 0 {
		return nil, errors.New("the load acts in the wall holes, so wall_holes must be at least 1")
	}
	s := &Static{Exclusion: env.Float("stress_exclusion")}
	if s.Material, err = parseMaterial(env.Params["material"], false); err != nil {
		return nil, err
	}
	if s.Mesh, err = parseMesh(env.Params["mesh"]); err != nil {
		return nil, err
	}
	if s.Probes, err = parseProbes(env.Params["probes"]); err != nil {
		return nil, err
	}
	force, err := vecOf(env.Params["force"], "force", true)
	if err != nil {
		return nil, err
	}
	if force == (vec{}) {
		return nil, errors.New("the force is zero")
	}
	if s.Material.Density == 0 {
		return nil, errors.New("material: the bracket's mass needs a density")
	}
	t := b.Thickness
	all := Support{Name: "base", Hold: [3]bool{true, true, true}, At: Selector{On: "side", Side: "z_min"}}
	if env.Str("held") == "base_holes" {
		if len(b.BaseCenters) < 1 {
			return nil, errors.New("there are no base holes to hold the bracket by")
		}
		all.At = Selector{On: "hole", Diameter: b.BaseDiameter, Region: true, To: vec{b.BaseLength, b.Width, t}}
	}
	s.Supports = []Support{all}
	s.Loads = []Load{{Name: "load", Kind: "force", Vector: force, At: Selector{On: "hole", Diameter: b.WallDiameter, Region: true, From: vec{0, 0, t}, To: vec{t, b.Width, b.WallHeight}}}}

	env.Report(0.02, "building the bracket")
	built, err := b.Build(ctx, env, s.Material.Density, 0.1)
	if err != nil {
		return nil, err
	}
	step, err := env.Read("bracket.step", 256<<20)
	if err != nil {
		return nil, err
	}
	s.Geometry = &Geometry{Shape: "step", Step: step}
	res, err := s.Run(ctx, env)
	if err != nil {
		return res, err
	}
	for k, v := range built.Metrics {
		if _, taken := res.Metrics[k]; !taken {
			res.Set(k, v)
		}
	}
	res.Warnings = append(built.Warnings, res.Warnings...)
	return res, nil
}

func runScript(ctx context.Context, env *op.Env) (*op.Result, error) {
	file, err := cad.CheckInput(env, env.Str("file"), ".geo")
	if err != nil {
		return nil, err
	}
	if _, err := safepath.ReadRegular(file, 16<<20); err != nil {
		return nil, err
	}
	if _, err := gmshRun(ctx, env, "-"+env.Str("dimension"), "-order", env.Str("order"), "-format", "msh22", "-setnumber", "Mesh.Binary", "0", "-setnumber", "Mesh.SaveAll", "1", "-o", "mesh.msh", file); err != nil {
		return nil, err
	}
	m, err := loadMesh(env, "mesh.msh")
	if err != nil {
		return nil, err
	}
	if len(m.Tets)+len(m.Shell) == 0 {
		return nil, fmt.Errorf("%s made no surface or volume elements", path.Base(file))
	}
	res := &op.Result{}
	m.metrics(res)
	delete(res.Metrics, "element_size")
	res.Set("triangles", op.M(float64(len(m.Shell)), "", "triangles that bound no tetrahedron (quads count twice)"))
	if len(m.Tets) == 0 {
		delete(res.Metrics, "mesh_volume")
		delete(res.Metrics, "quality_min")
		delete(res.Metrics, "quality_mean")
	}
	if m.Others > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d elements of other kinds (bricks, prisms, ...) are in mesh.msh but are not measured or drawn.", m.Others))
	}
	res.Add(m.view("Mesh", nil))
	return res, nil
}
