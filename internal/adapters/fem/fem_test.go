package fem

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

type bench struct {
	*testing.T
	m *jobs.Manager
	p *project.Project
}

func newBench(t *testing.T, need ...string) *bench {
	t.Helper()
	reg := tools.NewRegistry()
	for _, id := range need {
		if _, err := reg.Find(id); err != nil {
			t.Skip(err)
		}
	}
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	m := jobs.NewManager(events.NewHub(), reg, sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return &bench{t, m, p}
}

func (b *bench) submit(req jobs.Request) *jobs.Record {
	b.Helper()
	req.Project, req.Actor = b.p, jobs.Actor{Kind: "person", Via: "test"}
	r, err := b.m.Submit(req)
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil || !jobs.Terminal(r.Status) {
		b.Fatalf("run did not end: %v %v", r, err)
	}
	return r
}

func (b *bench) ok(operation string, params map[string]any) *jobs.Record {
	b.Helper()
	r := b.submit(jobs.Request{Operation: operation, Params: params})
	if r.Status != jobs.Succeeded {
		b.Fatalf("%s: %s %+v", operation, r.Status, r.Error)
	}
	return r
}

func (b *bench) fails(operation string, params map[string]any, want string) {
	b.Helper()
	r := b.submit(jobs.Request{Operation: operation, Params: params})
	if r.Status != jobs.Failed || r.Error == nil || !strings.Contains(r.Error.Message, want) {
		b.Errorf("%s: got %s %+v, want a failure with %q", operation, r.Status, r.Error, want)
	}
}

// near checks a metric against a reference with a relative tolerance.
func (b *bench) near(r *jobs.Record, name string, want, rel float64) {
	b.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		b.Errorf("%s: no metric %s", r.Operation, name)
		return
	}
	got := float64(m.Value)
	d := math.Abs(got-want) / math.Abs(want)
	if want == 0 {
		d = math.Abs(got)
	}
	b.Logf("%-22s %.6g (reference %.6g, off %.2g)", name, got, want, d)
	if !(d <= rel) {
		b.Errorf("%s: %s = %.8g, want %.8g within %g", r.Operation, name, got, want, rel)
	}
}

type obj = map[string]any
type list = []any

const youngs = 210000.0

func box(l, w, h float64) obj { return obj{"shape": "box", "length": l, "width": w, "height": h} }
func side(s string, more ...any) obj {
	o := obj{"on": "side", "side": s}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

// symmetric holds the three low sides against sliding only.
func symmetric() list {
	return list{side("x_min", "x", true, "y", false, "z", false), side("y_min", "x", false, "y", true, "z", false), side("z_min", "x", false, "y", false, "z", true)}
}

func TestUniaxialPatch(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	// Uniform tension is in the element's space, so the answer is exact on any mesh.
	for _, mesh := range []obj{{"size": 5.0}, {"size": 5.0, "structured": false}, {"size": 5.0, "order": "1"}} {
		r := b.ok("fem.static", obj{"geometry": box(40, 10, 20), "mesh": mesh, "supports": symmetric(),
			"loads": list{side("x_max", "kind", "force", "force", list{"4 kN", 0.0, 0.0})}, "probes": list{obj{"name": "tip", "point": list{40.0, 10.0, 20.0}}, obj{"name": "mid", "point": list{17.0, 3.0, 11.0}}}})
		b.near(r, "mid_sxx", 20, 5e-5)
		b.near(r, "max_von_mises", 20, 5e-5)
		b.near(r, "tip_ux", 20*40/youngs, 1e-5)
		b.near(r, "tip_uy", -0.3*20*10/youngs, 1e-5)
		b.near(r, "tip_uz", -0.3*20*20/youngs, 1e-5)
		b.near(r, "reaction_x", -4000, 1e-5)
		b.near(r, "balance_error", 0, 1e-5)
		b.near(r, "mesh_volume", 8000, 1e-9)
		b.near(r, "strain_energy", 0.5*4000*20*40/youngs/1000, 1e-5)
		b.near(r, "safety_factor", 235.0/20, 5e-5)
	}
	// The same as a negative pressure.
	r := b.ok("fem.static", obj{"geometry": box(40, 10, 20), "mesh": obj{"size": 10.0}, "supports": symmetric(), "loads": list{side("x_max", "kind", "pressure", "pressure", "-20 MPa")}})
	b.near(r, "max_von_mises", 20, 5e-5)
	b.near(r, "reaction_x", -4000, 1e-5)
}

func cantilever(size float64) obj {
	return obj{"geometry": box(100, 10, 10), "mesh": obj{"size": size}, "probes": list{obj{"name": "tip", "point": list{100.0, 5.0, 5.0}}, obj{"name": "mid", "point": list{50.0, 5.0, 10.0}}}}
}

// timoshenko is the tip deflection of the default cantilever: 100 N on a
// 100 x 10 x 10 mm steel beam, with Cowper's shear coefficient.
func timoshenko() (bending, total float64) {
	I, G, k := 1e4/12, youngs/2.6, 10*1.3/(12+11*0.3)
	bending = 100 * 1e6 / (3 * youngs * I)
	return bending, bending + 100*100/(k*G*100)
}

func TestCantileverAgainstBeamTheory(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	eb, tim := timoshenko()
	r := b.ok("fem.static", cantilever(2.5))
	b.near(r, "tip_uz", -tim, 0.01)
	b.near(r, "tip_uz", -eb, 0.02)
	b.near(r, "mid_sxx", 30, 0.01)
	b.near(r, "reaction_z", 100, 1e-4)
	b.near(r, "balance_error", 0, 1e-4)
	if r.Views[0].Type != op.ViewMesh {
		t.Fatalf("views %+v", r.Views)
	}
	v, err := jobs.LoadView(b.p, r.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := len(v.Mesh.Positions) / 3
	if n == 0 || len(v.Mesh.Displacement) != 3*n || len(v.Mesh.Scalars) != 2 || len(v.Mesh.Scalars[0].Values) != n || v.Mesh.Scalars[0].Name != "von Mises stress" || len(v.Mesh.Edges) == 0 {
		t.Errorf("mesh view is incomplete: %d points", n)
	}
	if len(r.Solvers) != 2 {
		t.Errorf("solvers %+v", r.Solvers)
	}
}

func TestCantileverConverges(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	r := b.submit(jobs.Request{Operation: "fem.static", Params: cantilever(5), Sweep: &study.Sweep{Param: "mesh.size", Values: list{"10 mm", "5 mm", "2.5 mm"}},
		Convergence: &study.Convergence{Metric: "strain_energy", Size: "h"}})
	if r.Status != jobs.Succeeded {
		t.Fatalf("%s %+v", r.Status, r.Error)
	}
	_, tim := timoshenko()
	b.near(r, "extrapolated", 100*tim/2/1000, 0.01)
	order := float64(r.Metrics["convergence_order"].Value)
	t.Logf("order %.2f, error %.2g", order, float64(r.Metrics["discretization_error"].Value))
	if order < 1 || order > 5 {
		t.Errorf("observed order %g", order)
	}
	if e := float64(r.Metrics["discretization_error"].Value); !(e < 0.005) {
		t.Errorf("estimated error %g", e)
	}
}

func TestThickTubeUnderPressure(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	// Lame: inner radius 10, outer 20, 10 MPa inside, free ends.
	r := b.ok("fem.static", obj{"geometry": obj{"shape": "tube", "diameter": 40.0, "inner_diameter": 20.0, "height": 6.0, "sector": "quarter"}, "mesh": obj{"size": 1.5, "structured": false},
		"supports": symmetric(), "loads": list{obj{"kind": "pressure", "on": "hole", "diameter": 20.0, "pressure": "10 MPa"}},
		"probes": list{obj{"name": "bore", "point": list{10.0, 0.0, 3.0}}, obj{"name": "rim", "point": list{20.0, 0.0, 3.0}}}})
	b.near(r, "bore_syy", 10*500.0/300, 0.02)
	b.near(r, "bore_sxx", -10, 0.03)
	b.near(r, "rim_syy", 10*200.0/300, 0.02)
	b.near(r, "bore_ux", 10*10/youngs*(5.0/3+0.3), 0.005)
	b.near(r, "mesh_volume", math.Pi/4*300*6, 1e-4)
	b.near(r, "reaction_x", -10*10*6, 1e-3)
}

func TestHangingBarUnderGravity(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	sup := symmetric()
	sup[2] = side("z_max", "x", false, "y", false, "z", true)
	r := b.ok("fem.static", obj{"geometry": box(20, 20, 1000), "mesh": obj{"size": 20.0}, "supports": sup, "loads": list{obj{"kind": "gravity"}},
		"probes": list{obj{"name": "low", "point": list{10.0, 10.0, 0.0}}}})
	rho, g := 7850e-12, 9806.65
	b.near(r, "low_uz", -rho*g*1e6/(2*youngs), 1e-3)
	b.near(r, "reaction_z", 7850*4e-4*9.80665, 1e-3)
	b.near(r, "max_von_mises", rho*g*1000, 0.02)
}

func TestPlateWithHoleFromFreeCAD(t *testing.T) {
	b := newBench(t, "freecad", "gmsh", "calculix")
	// A quarter of a 100 mm wide, 2 mm thick plate with a 20 mm hole.
	cadRun := b.ok("cad.part", obj{"features": list{
		obj{"kind": "box", "width": 100.0, "depth": 50.0, "height": 2.0, "anchor": "corner"},
		obj{"operation": "cut", "kind": "cylinder", "diameter": 20.0, "height": 10.0}}})
	data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", cadRun.ID, "work", "part.step"))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.p.WriteBytes("models/plate.step", data); err != nil {
		t.Fatal(err)
	}
	r := b.ok("fem.static", obj{"geometry": obj{"shape": "step", "file": "models/plate.step"}, "supports": symmetric(),
		"loads": list{side("x_max", "kind", "pressure", "pressure", -10.0)},
		"mesh":  obj{"size": 5.0, "refine": list{obj{"point": list{0.0, 10.0, 1.0}, "radius": 4.0, "size": 0.7}}}, "probes": list{obj{"name": "edge", "point": list{0.0, 10.0, 1.0}}}})
	// Howland's finite-width factor in Peterson's polynomial form, on the net section.
	x := 1 - 20.0/100
	kt := 2 + 0.284*x - 0.6*x*x + 1.32*x*x*x
	b.near(r, "edge_sxx", kt*10/x, 0.02)
	b.near(r, "reaction_x", -1000, 1e-3)
	b.near(r, "mesh_volume", 2*(5000-math.Pi*100/4), 1e-4)
}

func TestBracketFromCADToStress(t *testing.T) {
	b := newBench(t, "freecad", "gmsh", "calculix")
	r := b.ok("fem.bracket", obj{"held": "base_underside", "mesh": obj{"size": 2.5, "per_circle": 16}, "force": list{100.0, 0.0, 0.0},
		"bracket": obj{"fillet_radius": 0.0, "wall_height": 85.0, "wall_hole_height": 75.0}, "probes": list{obj{"name": "root", "point": list{5.0, 25.0, 25.0}}}})
	b.near(r, "reaction_x", -100, 1e-3)
	b.near(r, "balance_error", 0, 1e-4)
	b.near(r, "mesh_volume", float64(r.Metrics["volume"].Value), 1e-3)
	b.near(r, "holes", 4, 0)
	// The wall is a 50 x 5 mm cantilever, so 50 mm below the load the bending
	// stress is 6 M / (b t^2). Pushing along +x squeezes the inner face.
	b.near(r, "root_szz", -6*100*50/(50.0*25), 0.03)
	if len(r.Solvers) != 3 {
		t.Errorf("solvers %+v", r.Solvers)
	}
	// Thicker is stiffer and stronger, with the default bolted base.
	thin := b.ok("fem.bracket", nil)
	thick := b.ok("fem.bracket", obj{"bracket": obj{"thickness": 8.0}, "held": "base_holes"})
	for _, k := range []string{"max_displacement", "max_von_mises_away"} {
		a, c := float64(thin.Metrics[k].Value), float64(thick.Metrics[k].Value)
		t.Logf("%s: 5 mm %.4g, 8 mm %.4g", k, a, c)
		if !(c < a) {
			t.Errorf("%s did not fall with thickness: %g to %g", k, a, c)
		}
	}
	b.near(thin, "reaction_z", 200, 1e-3)
}

func TestThermalReferences(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	k := 50.0
	mat := obj{"name": "custom", "conductivity": k}
	// Heat flux in at x = 0, convection at the far side: a straight line.
	r := b.ok("fem.thermal", obj{"geometry": box(50, 20, 20), "material": mat, "mesh": obj{"size": 10.0},
		"conditions": list{side("x_min", "kind", "heat", "flux", "20 kW/m^2"), side("x_max", "kind", "convection", "temperature", 25.0, "coefficient", 200.0, "name", "air")}})
	b.near(r, "min_temperature", 25+20000.0/200, 1e-4)
	b.near(r, "max_temperature", 25+100+20000*0.05/k, 1e-4)
	b.near(r, "air_heat", -20000*4e-4, 1e-4)
	b.near(r, "max_heat_flux", 20000, 1e-4)
	b.near(r, "balance_error", 0, 1e-4)
	// Heat made inside a slab with both sides held: a parabola, q L^2 / 8 k.
	r = b.ok("fem.thermal", obj{"geometry": box(40, 10, 10), "material": mat, "mesh": obj{"size": 5.0}, "generation": "5 MW/m^3",
		"conditions": list{side("x_min", "kind", "temperature", "temperature", 30.0, "name", "left"), side("x_max", "kind", "temperature", "temperature", 30.0)},
		"probes":     list{obj{"name": "mid", "point": list{20.0, 5.0, 5.0}}}})
	b.near(r, "mid_temperature", 30+5e6*0.04*0.04/(8*k), 1e-4)
	b.near(r, "left_heat", -5e6*0.02*1e-4, 1e-3)
	b.near(r, "balance_error", 0, 1e-3)
	// Radial conduction through a quarter tube.
	r = b.ok("fem.thermal", obj{"geometry": obj{"shape": "tube", "diameter": 40.0, "inner_diameter": 20.0, "height": 10.0, "sector": "quarter"}, "material": mat, "mesh": obj{"size": 2.5},
		"conditions": list{obj{"kind": "temperature", "on": "hole", "diameter": 20.0, "temperature": 100.0, "name": "bore"}, obj{"kind": "temperature", "on": "face", "point": list{20 * math.Cos(0.7), 20 * math.Sin(0.7), 5.0}, "temperature": 0.0, "name": "rim"}},
		"probes":     list{obj{"name": "mid", "point": list{15 * math.Cos(0.5), 15 * math.Sin(0.5), 5.0}}}})
	b.near(r, "bore_heat", 2*math.Pi*k*0.01*100/math.Log(2)/4, 2e-3)
	b.near(r, "mid_temperature", 100*math.Log(20.0/15)/math.Log(2), 2e-3)
	b.near(r, "balance_error", 0, 1e-3)
	b.fails("fem.thermal", obj{"conditions": list{side("x_min", "kind", "heat", "power", 5.0)}}, "at least one fixed temperature")
	b.fails("fem.thermal", obj{"material": obj{"name": "custom"}}, "needs the conductivity")
}

func TestSelectorsAndFailures(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	b.fails("fem.static", obj{"supports": list{side("x_min", "x", true, "y", false, "z", false)}}, "free to slide or turn")
	b.fails("fem.static", obj{"loads": list{obj{"kind": "pressure", "on": "hole", "pressure": 1.0}}}, "no face matches")
	b.fails("fem.static", obj{"loads": list{obj{"kind": "pressure", "on": "face", "point": list{100.0, 0.0, 5.0}, "pressure": 1.0}}}, "edge of two faces")
	b.fails("fem.static", obj{"mesh": obj{"size": 0.05}}, "more than max_nodes")
	b.fails("fem.static", obj{"probes": list{obj{"point": list{500.0, 0.0, 0.0}}}}, "outside the part")
	b.fails("fem.static", obj{"geometry": obj{"shape": "tube", "diameter": 10.0}}, "inner_diameter")
	b.fails("fem.static", obj{"stress_exclusion": 1000.0, "mesh": obj{"size": 5.0}}, "leaves out the whole part")
	b.fails("fem.static", obj{"material": obj{"name": "custom", "youngs_modulus": 1000.0}}, "needs youngs_modulus and poisson")
	b.fails("fem.static", obj{"probes": list{obj{"name": "a\n*INCLUDE,INPUT=/etc/passwd", "point": list{1.0, 1.0, 1.0}}}}, "use lower-case letters")
	if err := b.p.WriteBytes("models/junk.step", []byte("SystemCall \"touch pwned\";")); err != nil {
		t.Fatal(err)
	}
	b.fails("fem.static", obj{"geometry": obj{"shape": "step", "file": "models/junk.step"}}, "STEP file")
	// Selecting by box and point: a beam on two edges cannot be done with faces, but three points hold a block.
	r := b.ok("fem.static", obj{"geometry": box(20, 20, 20), "mesh": obj{"size": 5.0}, "supports": list{
		obj{"on": "point", "point": list{0.0, 0.0, 0.0}}, obj{"on": "point", "point": list{20.0, 0.0, 0.0}, "x": false}, obj{"on": "point", "point": list{0.0, 20.0, 0.0}, "x": false, "y": false}},
		"loads":  list{side("x_max", "kind", "pressure", "pressure", 5.0), obj{"kind": "pressure", "on": "box", "from": list{-1.0, -1.0, -1.0}, "to": list{1.0, 21.0, 21.0}, "pressure": 5.0}},
		"probes": list{obj{"name": "mid", "point": list{10.0, 10.0, 10.0}}}})
	b.near(r, "mid_sxx", -5, 1e-4)
	b.near(r, "reaction_x", 0, 1e-3)
}

func TestMeshOperations(t *testing.T) {
	b := newBench(t, "gmsh")
	r := b.ok("fem.mesh", obj{"geometry": obj{"shape": "cylinder", "diameter": 20.0, "height": 30.0}, "mesh": obj{"size": 4.0}})
	b.near(r, "mesh_volume", math.Pi*100*30, 1e-3)
	b.near(r, "faces", 3, 0)
	if q := float64(r.Metrics["quality_min"].Value); !(q > 0.1) {
		t.Errorf("quality %g", q)
	}
	// Gmsh scripts can start programs, so they need approval.
	o, _ := op.Get("fem.gmsh_script")
	if o.Spec().Risk != op.Code {
		t.Fatal("Gmsh scripts must be marked as code")
	}
	for _, id := range []string{"fem.static", "fem.bracket", "fem.thermal", "fem.mesh"} {
		if o, _ := op.Get(id); o.Spec().Risk != op.Safe {
			t.Errorf("%s should be safe", id)
		}
	}
	_ = b.p.WriteBytes("ball.geo", []byte("SetFactory(\"OpenCASCADE\");\nSphere(1) = {0,0,0,5};\nMesh.MeshSizeMax = 1.5;\nPhysical Volume(\"ball\") = {1};\n"))
	_ = b.p.WriteBytes("bad.geo", []byte("Box(1) = {0,0,0\n"))
	r = b.ok("fem.gmsh_script", obj{"file": "ball.geo", "order": "2"})
	b.near(r, "mesh_volume", math.Pi*500/3, 1e-2)
	b.fails("fem.gmsh_script", obj{"file": "bad.geo"}, "")
}

func TestBondedSolids(t *testing.T) {
	b := newBench(t, "freecad", "gmsh", "calculix")
	half := func(name string, x float64) obj {
		return obj{"name": name, "kind": "box", "width": 20.0, "depth": 10.0, "height": 10.0, "anchor": "corner", "position": list{x, 0.0, 0.0}}
	}
	run := b.ok("cad.assembly", obj{"parts": list{half("A", 0), half("B", 20)}})
	data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", run.ID, "work", "assembly.step"))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.p.WriteBytes("models/two.step", data); err != nil {
		t.Fatal(err)
	}
	p := obj{"geometry": obj{"shape": "step", "file": "models/two.step"}, "mesh": obj{"size": 5.0}, "supports": symmetric(), "loads": list{side("x_max", "kind", "pressure", "pressure", -20.0)},
		"probes": list{obj{"name": "joint", "point": list{20.0, 5.0, 5.0}}, obj{"name": "tip", "point": list{40.0, 5.0, 5.0}}}}
	b.fails("fem.static", p, "2 separate solids")
	p["geometry"].(obj)["bonded"] = true
	r := b.ok("fem.static", p)
	b.near(r, "joint_sxx", 20, 5e-5)
	b.near(r, "tip_ux", 20*40/youngs, 5e-5)
	b.near(r, "mesh_volume", 4000, 1e-6)
}

func init() {
	// ccx is only ever given decks Crimson wrote, so a broken one needs its own operation.
	op.Register(op.Func{S: op.Spec{ID: "test.ccx", Domain: "test", Title: "Broken deck", Params: schema.Obj()}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		d := &deck{}
		d.line("*NODE\n1, 0, 0, 0\n*ELEMENT, TYPE=NOPE\n1, 1")
		_, _, _, err := solveCCX(ctx, env, d, 1)
		return nil, err
	}})
}

func TestSolverErrorIsReported(t *testing.T) {
	b := newBench(t, "calculix")
	b.fails("test.ccx", nil, "CalculiX: *ERROR")
}

func TestCancelStopsTheSolver(t *testing.T) {
	b := newBench(t, "gmsh", "calculix")
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "fem.static", Params: obj{"geometry": box(100, 100, 100), "mesh": obj{"size": 4.0}}})
	if err != nil {
		t.Fatal(err)
	}
	for range 300 {
		time.Sleep(100 * time.Millisecond)
		if s, err := b.m.Get(b.p, r.ID); err == nil && strings.HasPrefix(s.Message, "solving") {
			break
		}
	}
	time.Sleep(300 * time.Millisecond)
	if err := b.m.Cancel(b.p, r.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil || r.Status != jobs.Cancelled {
		t.Fatalf("status %s %v", r.Status, err)
	}
}
