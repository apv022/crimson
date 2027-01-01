package cad

import (
	"context"
	"encoding/binary"
	"encoding/json"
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

func (b *bench) run(operation string, params map[string]any) *jobs.Record {
	b.Helper()
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: operation, Params: params, Actor: jobs.Actor{Kind: "person", Via: "test"}})
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil || !jobs.Terminal(r.Status) {
		b.Fatalf("run did not end: %v %v", r, err)
	}
	return r
}

func (b *bench) ok(operation string, params map[string]any) *jobs.Record {
	b.Helper()
	r := b.run(operation, params)
	if r.Status != jobs.Succeeded {
		b.Fatalf("%s: %s %+v", operation, r.Status, r.Error)
	}
	return r
}

func (b *bench) fails(operation string, params map[string]any, want string) *jobs.Record {
	b.Helper()
	r := b.run(operation, params)
	if r.Status != jobs.Failed || r.Error == nil || !strings.Contains(r.Error.Message, want) {
		b.Fatalf("%s: got %s %+v, want a failure with %q", operation, r.Status, r.Error, want)
	}
	return r
}

func (b *bench) near(r *jobs.Record, name string, want, tol float64) {
	b.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		b.Errorf("%s: no metric %s", r.Operation, name)
		return
	}
	if d := math.Abs(float64(m.Value) - want); !(d <= tol) {
		b.Errorf("%s: %s = %.9g, want %.9g ± %.2g", r.Operation, name, float64(m.Value), want, tol)
	}
}

func (b *bench) artifact(r *jobs.Record, name string) []byte {
	b.Helper()
	data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", r.ID, "work", name))
	if err != nil {
		b.Fatal(err)
	}
	return data
}

func views(b *bench, r *jobs.Record, kind string) int {
	n := 0
	for i, v := range r.Views {
		if v.Type != kind {
			continue
		}
		n++
		got, err := jobs.LoadView(b.p, r.ID, i, 0)
		if err != nil {
			b.Fatal(err)
		}
		if kind == op.ViewMesh && (len(got.Mesh.Triangles) == 0 || len(got.Mesh.Positions) == 0) {
			b.Errorf("%s: the mesh view is empty", r.Operation)
		}
	}
	return n
}

func TestBracketMatchesHandCalculation(t *testing.T) {
	b := newBench(t, "freecad")
	r := b.ok("cad.bracket", nil)
	// Profile: 60x5 + 45x5 + 36(1-pi/4), extruded 50, minus four 6.6 mm holes through 5 mm.
	area := 60*5 + 45*5 + 36*(1-math.Pi/4)
	vol := area*50 - 4*math.Pi*3.3*3.3*5
	b.near(r, "volume", vol, 1e-3)
	b.near(r, "mass", vol*7850e-9, 1e-9)
	for k, v := range map[string]float64{"size_x": 60, "size_y": 50, "size_z": 50, "holes": 4, "base_hole_diameter": 6.6, "wall_hole_diameter": 6.6,
		"fillet_radius_min": 6, "hole_pitch_min": 25, "valid": 1, "solids": 1, "com_y": 25,
		// Nearest edge: 12.5 mm at the sides against 20 at the end of the base and 15 at the top.
		"edge_distance_ratio": 12.5 / 6.6} {
		b.near(r, k, v, 1e-6)
	}
	if views(b, r, op.ViewMesh) != 1 || views(b, r, op.ViewTable) != 1 {
		t.Errorf("views: %+v", r.Views)
	}
	if len(r.Solvers) != 1 || r.Solvers[0].Version == "" {
		t.Errorf("solver provenance: %+v", r.Solvers)
	}

	// The STL goes through the independent Go reader.
	m, err := ReadSTL(b.artifact(r, "bracket.stl"))
	if err != nil {
		t.Fatal(err)
	}
	p := m.Measure()
	if p.OpenEdges != 0 || p.Shells != 1 || math.Abs(p.Volume-vol)/vol > 2e-3 {
		t.Errorf("STL: open %d shells %d volume %g want %g", p.OpenEdges, p.Shells, p.Volume, vol)
	}

	// glTF is metres with y up.
	min, max := glbBounds(t, b.artifact(r, "bracket.glb"))
	want := [2]vec{{0, 0, -0.05}, {0.06, 0.05, 0}}
	for k := range 3 {
		if math.Abs(min[k]-want[0][k]) > 1e-6 || math.Abs(max[k]-want[1][k]) > 1e-6 {
			t.Errorf("glTF bounds %v %v, want %v", min, max, want)
		}
	}

	// STEP round trip.
	if err := b.p.WriteBytes("models/b.step", b.artifact(r, "bracket.step")); err != nil {
		t.Fatal(err)
	}
	s := b.ok("cad.measure", map[string]any{"file": "models/b.step", "density": "2700 kg/m^3"})
	b.near(s, "volume", vol, 1e-3)
	b.near(s, "mass", vol*2700e-9, 1e-9)
	b.near(s, "holes", 4, 0)
	b.near(s, "size_x", 60, 1e-6)
}

// glbBounds reads the position accessors of a glTF file whose nodes have no
// transforms.
func glbBounds(t *testing.T, data []byte) (lo, hi vec) {
	t.Helper()
	n := binary.LittleEndian.Uint32(data[12:])
	var g struct {
		Accessors []struct {
			Min, Max []float64
		}
		Meshes []struct {
			Primitives []struct{ Attributes map[string]int }
		}
		Nodes []struct{ Translation, Rotation, Matrix []float64 }
	}
	if err := json.Unmarshal(data[20:20+n], &g); err != nil {
		t.Fatal(err)
	}
	lo, hi = vec{9e9, 9e9, 9e9}, vec{-9e9, -9e9, -9e9}
	for _, nd := range g.Nodes {
		if nd.Translation != nil || nd.Rotation != nil || nd.Matrix != nil {
			t.Fatal("unexpected node transform")
		}
	}
	for _, m := range g.Meshes {
		for _, p := range m.Primitives {
			a := g.Accessors[p.Attributes["POSITION"]]
			for k := range 3 {
				lo[k], hi[k] = math.Min(lo[k], a.Min[k]), math.Max(hi[k], a.Max[k])
			}
		}
	}
	return
}

func TestBracketRejectsImpossibleShapes(t *testing.T) {
	b := newBench(t, "freecad")
	b.fails("cad.bracket", map[string]any{"base_hole_offset": "12 mm"}, "cut into the corner")
	b.fails("cad.bracket", map[string]any{"base_hole_offset": "58 mm"}, "break through the end")
	b.fails("cad.bracket", map[string]any{"base_holes": 5.0}, "do not fit")
	b.fails("cad.bracket", map[string]any{"fillet_radius": "60 mm"}, "base_length must be more")
	if _, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "cad.bracket", Params: map[string]any{"width": "3 kg"}}); err == nil {
		t.Error("a mass was accepted as a length")
	}
}

func TestPartPrimitivesAndFillets(t *testing.T) {
	b := newBench(t, "freecad")
	for _, c := range []struct {
		shape        map[string]any
		volume, area float64
	}{
		{map[string]any{"kind": "box", "width": 10.0, "depth": 20.0, "height": 30.0}, 6000, 2200},
		{map[string]any{"kind": "cylinder", "diameter": 10.0, "height": 30.0}, math.Pi * 25 * 30, 2*math.Pi*25 + math.Pi*300},
		{map[string]any{"kind": "tube", "diameter": 10.0, "inner_diameter": 6.0, "height": 30.0}, math.Pi * 16 * 30, 2*math.Pi*16 + math.Pi*480},
		{map[string]any{"kind": "sphere", "diameter": 10.0}, math.Pi * 1000 / 6, math.Pi * 100},
		{map[string]any{"kind": "cone", "diameter": 10.0, "top_diameter": 4.0, "height": 12.0}, math.Pi * 12 / 3 * (25 + 10 + 4), math.Pi*(29) + math.Pi*7*math.Sqrt(153)},
	} {
		r := b.ok("cad.part", map[string]any{"features": []any{c.shape}})
		b.near(r, "volume", c.volume, 1e-6*c.volume)
		b.near(r, "area", c.area, 1e-6*c.area)
		b.near(r, "com_z", 0, 1e-6*30+boolTo(c.shape["kind"] == "cone")*3)
	}
	// Box minus a through hole, vertical edges rounded: area 40x30 - (4-pi) r^2 - pi/4 d^2.
	r := b.ok("cad.part", map[string]any{"fillet_radius": "4 mm", "features": []any{
		map[string]any{"kind": "box", "width": 40.0, "depth": 30.0, "height": 10.0},
		map[string]any{"kind": "cylinder", "operation": "cut", "diameter": 12.0, "height": 20.0}}})
	b.near(r, "volume", 10*(1200-(4-math.Pi)*16-math.Pi*36), 1e-3)
	b.near(r, "holes", 1, 0)
	b.near(r, "hole_diameter_max", 12, 1e-9)
	// Inertia of a rotated box: 10x20x30 mm turned 90 degrees about x swaps y and z.
	r = b.ok("cad.part", map[string]any{"density": 1000.0, "features": []any{map[string]any{"kind": "box", "width": 10.0, "depth": 20.0, "height": 30.0, "rotation": []any{"90 deg", 0.0, 0.0}, "position": []any{1.0, 2.0, 3.0}}}})
	mass := 6000 * 1000e-9
	b.near(r, "ixx", mass*(400+900)/12, 1e-9)
	b.near(r, "iyy", mass*(100+400)/12, 1e-9)
	b.near(r, "izz", mass*(100+900)/12, 1e-9)
	b.near(r, "size_y", 30, 1e-6)
	b.near(r, "com_y", 2, 1e-9)

	b.fails("cad.part", map[string]any{"features": []any{map[string]any{"kind": "cylinder", "diameter": 5.0}}}, "needs height")
	b.fails("cad.part", map[string]any{"features": []any{map[string]any{"kind": "sphere", "diameter": 5.0}, map[string]any{"kind": "box", "operation": "cut", "width": 50.0, "depth": 50.0, "height": 50.0}}}, "nothing is left")
	// The kernel itself fails here; freecadcmd alone would exit 0.
	b.fails("cad.part", map[string]any{"fillet_radius": 40.0, "features": []any{map[string]any{"kind": "box", "width": 10.0, "depth": 10.0, "height": 10.0}}}, "does not fit these edges")
}

func boolTo(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func TestAssembly(t *testing.T) {
	b := newBench(t, "freecad")
	box := func(name string, x float64) map[string]any {
		return map[string]any{"name": name, "kind": "box", "width": 10.0, "depth": 10.0, "height": 10.0, "position": []any{x, 0.0, 0.0}, "density": 1000.0}
	}
	// A and B overlap by 2 mm, C stands 3 mm clear of B, D touches C.
	r := b.ok("cad.assembly", map[string]any{"parts": []any{box("A", 0), box("B", 8), box("C", 21), box("D", 31)}})
	b.near(r, "interferences", 1, 0)
	b.near(r, "interference_volume", 200, 1e-6)
	b.near(r, "clearance_min", 0, 1e-9)
	b.near(r, "mass", 0.004, 1e-12)
	b.near(r, "com_x", 15, 1e-9)
	b.near(r, "solids", 4, 0)
	if r.Views[0].Type != op.ViewMesh || views(b, r, op.ViewTable) != 2 {
		t.Errorf("views: %+v", r.Views)
	}
	// Two unit densities 10 mm cubes 20 mm apart: Iyy = 2(m s^2/6 + m 10^2).
	heavy := box("Heavy", 20)
	heavy["density"] = 3000.0
	r = b.ok("cad.assembly", map[string]any{"parts": []any{box("A", 0), heavy}})
	b.near(r, "com_x", 15, 1e-9)
	b.near(r, "ixx", 0.004*100/6, 1e-9)
	b.near(r, "iyy", 0.004*100/6+0.001*225+0.003*25, 1e-9)
	b.near(r, "clearance_min", 10, 1e-9)
	// A part wholly inside another is an overlap, not a clearance.
	ball := map[string]any{"name": "Ball", "kind": "sphere", "diameter": 4.0}
	r = b.ok("cad.assembly", map[string]any{"parts": []any{box("A", 0), ball}})
	b.near(r, "interference_volume", math.Pi*64/6, 1e-6)

	// Names survive the STEP export and the file works as a part again.
	if err := b.p.WriteBytes("models/a.step", b.artifact(r, "assembly.step")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b.artifact(r, "assembly.step")), "'Ball'") {
		t.Error("the part name is missing from the STEP file")
	}
	r = b.ok("cad.assembly", map[string]any{"parts": []any{map[string]any{"kind": "step", "file": "models/a.step", "position": []any{100.0, 0.0, 0.0}}}})
	b.near(r, "min_x", 95, 1e-6)
	b.fails("cad.assembly", map[string]any{"parts": []any{box("A", 0), box("A", 5)}}, "two parts are called")
	b.fails("cad.assembly", map[string]any{"parts": []any{box(`x"); import os`, 0)}}, "use up to 80 letters")
}

func TestMeasureRejectsBadFiles(t *testing.T) {
	b := newBench(t, "freecad")
	for name, data := range map[string]string{
		"models/junk.step": "hello", "models/empty.step": "", "models/x.txt": "x", "models/x.FCStd": "PK",
		// A file parameter must not be able to plant a FreeCAD start-up script in the private home.
		".home/.local/share/FreeCAD/v26-3/Mod/x/Init.py": "open('/tmp/pwned','w')",
		".home/part.step": "ISO-10303-21;", "part.step": "x",
	} {
		full := filepath.Join(b.p.Root, name)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b.fails("cad.measure", map[string]any{"file": "models/junk.step"}, "could not be read as STEP")
	b.fails("cad.measure", map[string]any{"file": "models/empty.step"}, "could not be read as STEP")
	// Other kinds of files, and the folders Crimson uses inside a run, are
	// refused before a run is created.
	for file, why := range map[string]string{"models/x.FCStd": "is not a .step or .stp file", ".home/.local/share/FreeCAD/v26-3/Mod/x/Init.py": "is not a .step or .stp file", ".home/part.step": "reserved folder"} {
		_, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "cad.measure", Params: map[string]any{"file": file}, Actor: jobs.Actor{Kind: "person", Via: "test"}})
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", file, err)
		}
	}
	b.fails("cad.measure", map[string]any{"file": "part.step"}, "a run writes a file of this name")
}

func TestMeasureMesh(t *testing.T) {
	b := newBench(t)
	// A tetrahedron with legs 2, 3, 4: volume 4, centroid at a quarter of each leg.
	facet := func(p ...[3]string) string {
		s := "facet normal 0 0 0\nouter loop\n"
		for _, v := range p {
			s += "vertex " + v[0] + " " + v[1] + " " + v[2] + "\n"
		}
		return s + "endloop\nendfacet\n"
	}
	o, x, y, z := [3]string{"0", "0", "0"}, [3]string{"2", "0", "0"}, [3]string{"0", "3", "0"}, [3]string{"0", "0", "4"}
	tetra := "solid t\n" + facet(o, y, x) + facet(o, x, z) + facet(o, z, y)
	put := func(name, s string) {
		if err := b.p.WriteBytes(name, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	put("t.stl", tetra+facet(x, y, z)+"endsolid t\n")
	put("open.stl", tetra+"endsolid t\n")
	put("cut.stl", tetra+"facet normal 0 0 0\nouter loop\nvertex 1 2 3\n")
	put("bad.stl", "nothing here")
	r := b.ok("cad.measure_mesh", map[string]any{"file": "t.stl", "density": 1000.0})
	b.near(r, "volume", 4, 1e-12)
	b.near(r, "area", 3+4+6+0.5*math.Sqrt(144+64+36), 1e-12)
	b.near(r, "com_x", 0.5, 1e-12)
	b.near(r, "com_z", 1, 1e-12)
	// Tetrahedron about its centroid: Ixx = 3m/80 (b^2 + c^2), Ixy element = +m ab/80.
	b.near(r, "ixx", 4e-6*3*(9+16)/80, 1e-15)
	b.near(r, "ixy", 4e-6*6/80, 1e-15)
	b.near(r, "watertight", 1, 0)
	r = b.ok("cad.measure_mesh", map[string]any{"file": "t.stl", "unit": "in"})
	b.near(r, "volume", 4*25.4*25.4*25.4, 1e-6)
	r = b.ok("cad.measure_mesh", map[string]any{"file": "open.stl"})
	b.near(r, "open_edges", 3, 0)
	if _, has := r.Metrics["volume"]; has || len(r.Warnings) == 0 {
		t.Error("an open mesh reported a volume")
	}
	b.fails("cad.measure_mesh", map[string]any{"file": "cut.stl"}, "cut short")
	b.fails("cad.measure_mesh", map[string]any{"file": "bad.stl"}, "not an STL file")
}

func TestOpenSCAD(t *testing.T) {
	o, _ := op.Get("cad.openscad")
	if o.Spec().Risk != op.Code {
		t.Fatal("OpenSCAD programs must need approval")
	}
	b := newBench(t, "openscad")
	put := func(name, s string) {
		if err := b.p.WriteBytes(name, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	put("models/plate.scad", "w = 10; label=\"a\"; n = 64;\ndifference() { cube([w, 20, 5]); translate([w/2, 10, -1]) cylinder(d=6, h=7, $fn=n); }\necho(label);\n")
	put("models/bad.scad", "cube([1,2,3]\nsphere(;\n")
	put("models/empty.scad", "x = 1;\n")
	poly := 64.0 / 2 * 9 * math.Sin(2*math.Pi/64) // area of the regular 64-gon
	r := b.ok("cad.openscad", map[string]any{"file": "models/plate.scad", "variables": map[string]any{"w": 30.0, "label": `q"; cube(99); "`}})
	b.near(r, "size_x", 30, 1e-6)
	b.near(r, "volume", 5*(600-poly), 1e-2)
	b.near(r, "watertight", 1, 0)
	r = b.fails("cad.openscad", map[string]any{"file": "models/bad.scad"}, "OpenSCAD")
	if len(r.Diagnostics) == 0 || r.Diagnostics[0].Line == 0 {
		t.Errorf("no diagnostic line: %+v", r.Diagnostics)
	}
	b.fails("cad.openscad", map[string]any{"file": "models/empty.scad"}, "")
	b.fails("cad.openscad", map[string]any{"file": "models/plate.scad", "variables": map[string]any{"w=1;x": 1.0}}, "not an OpenSCAD variable")
}

func TestCancelStopsOpenSCAD(t *testing.T) {
	b := newBench(t, "openscad")
	if err := b.p.WriteBytes("slow.scad", []byte("minkowski() { sphere(10, $fn=200); minkowski() { sphere(5, $fn=200); sphere(3, $fn=200); } }")); err != nil {
		t.Fatal(err)
	}
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "cad.openscad", Params: map[string]any{"file": "slow.scad"}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := b.m.Cancel(b.p, r.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil || r.Status != jobs.Cancelled {
		t.Fatalf("status %s %v", r.Status, err)
	}
}

func TestPrototypeMigration(t *testing.T) {
	model := `{"schemaVersion":1,"units":"mm","parts":[
	 {"id":"box-1","name":"Box 1","kind":"box","dimensions":{"width":10,"depth":20,"height":30},"position":[1,2,3],"rotation":[20,30,40]},
	 {"id":"cylinder-1","name":"Pin/№1","kind":"cylinder","dimensions":{"diameter":8,"height":12},"position":[60,0,0],"rotation":[0,0,0]}]}`
	s, err := convertPrototype("cad/two.json", []byte(model))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{`, `{"schemaVersion":2,"units":"mm","parts":[]}`, `{"schemaVersion":1,"units":"in","parts":[{}]}`,
		strings.Replace(model, `"width":10`, `"width":0`, 1), strings.Replace(model, `"box","dim`, `"torus","dim`, 1)} {
		if _, err := convertPrototype("cad/x.json", []byte(bad)); err == nil {
			t.Errorf("accepted %.60s", bad)
		}
	}
	if s, err := convertPrototype("cad/other.json", []byte(`{"a":1}`)); s != nil || err != nil {
		t.Error("an unrelated JSON file was taken for a model")
	}
	registered := false
	for _, m := range study.Migrators() {
		registered = registered || m.Match("cad/two.json")
	}
	if !registered {
		t.Error("the migrator is not registered")
	}
	b := newBench(t, "freecad")
	r := b.ok(s.Operation, s.Params)
	b.near(r, "volume", 6000+math.Pi*16*12, 1e-3)
	// Bounds computed with the prototype's own geometry library, @jscad/modeling 2.13.0:
	// box-1 alone spans x -15.743826..17.743826, y -9.681178..13.681178, z -14.668947..20.668947.
	b.near(r, "min_x", -15.743826309089773, 1e-6)
	b.near(r, "min_y", -9.681178000248538, 1e-6)
	b.near(r, "size_z", 35.33789309500169, 1e-6)
}
