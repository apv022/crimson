package report

import (
	"bytes"
	"image/png"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
)

// Names, units and messages come from solvers and imported files.
var quoted = regexp.MustCompile(`"[^"]*"`)

func TestHostileTextStaysText(t *testing.T) {
	const evil = `"><img src=x onerror=alert(1)><script>alert(1)</script>&"'</style></title>` + "|\n# x ![p](http://tracker.invalid/a.png) [l][r]"
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P"+evil, evil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p.Root, "runs", "r1")
	series := op.Line(evil, []float64{0, 1}, []float64{math.Inf(1), 1})
	series.Unit = evil
	plot := op.PlotView(evil, evil, evil, evil, evil, series)
	plot.Plot.Y2 = &op.Axis{Label: evil, Unit: evil}
	views := []op.View{plot,
		op.TableView(evil, []op.Column{{Name: evil, Unit: evil}}, [][]any{{evil}, {map[string]any{evil: evil}}}),
		{Type: op.ViewText, Title: evil, Text: "```\n" + evil},
		{Type: op.ViewField, Title: evil, Field: &op.Field{Name: evil, Unit: evil, XUnit: evil, Nx: 2, Ny: 2, Dx: 1, Dy: 1, Values: []float64{1, 2, 3, 4}}},
		{Type: op.ViewMesh, Title: evil, Mesh: &op.Mesh{Unit: evil, Positions: []float64{0, 0, 0, 1, 0, 0, 0, 1, 0}, Triangles: []int{0, 1, 2}, Scalars: []op.Scalar{{Name: evil, Unit: evil, Values: []float64{1, 2, 3}}}}},
		{Type: op.ViewScene, Title: evil, Scene: &op.Scene{Time: []float64{0}, Bodies: []op.SceneBody{{Name: evil, Parent: evil, Mass: 1, Pos: []float64{0, 0, 0}, Quat: []float64{1, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "box", Size: []float64{1, 1, 1}}}}}}},
		{Type: op.ViewAnim, Title: evil, Anim: &op.Anim{Unit: evil, Time: []float64{0, 1}, Shapes: []op.Shape{{Name: evil, Kind: evil, Frames: []jsonx.Floats{{0, 0}, {1, 1}}}}}},
	}
	r := jobs.Record{Format: jobs.Format, Title: evil, Operation: evil, Study: evil, Status: jobs.Succeeded, Actor: jobs.Actor{Kind: evil, ID: evil}, Sandbox: evil,
		Metrics: map[string]op.Metric{evil: {Value: 1, Unit: evil, Description: evil}, "t": {Text: evil}}, Warnings: []string{evil}, Assumptions: []string{evil},
		Error: &jobs.RunError{Message: evil}, Params: map[string]any{evil: evil}, Solvers: []jobs.Solver{{Name: evil, Version: evil}}, Inputs: []jobs.Input{{Path: evil}}}
	for i, v := range views {
		r.Views = append(r.Views, jobs.ViewRef{Index: i, Type: v.Type, Title: v.Title})
		if err := jsonx.WriteFile(filepath.Join(dir, "views", string(rune('0'+i))+".json"), v, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := jsonx.WriteFile(filepath.Join(dir, "run.json"), r, 0o644); err != nil {
		t.Fatal(err)
	}
	md, page, err := Build(p, Options{Title: evil, Notes: evil, Requirements: []Requirement{{evil, evil, evil, evil, evil, evil}}})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(page, "<svg"); n < 3 {
		t.Errorf("only %d of the drawings are in the page", n)
	}
	for _, tag := range regexp.MustCompile(`<[a-zA-Z/!][^>]*>?`).FindAllString(page, -1) {
		if low := strings.ToLower(quoted.ReplaceAllString(tag, `""`)); strings.Contains(low, "onerror") || strings.HasPrefix(low, "<img") || strings.HasPrefix(low, "<script") {
			t.Fatalf("markup got into the page: %s", tag)
		}
	}
	if strings.Count(page, "</title>") != 1 || strings.Count(page, "</style>") != 1 {
		t.Error("text closed the title or style element")
	}
	md = strings.Replace(md, strings.ReplaceAll(evil, "<", "&lt;"), "", 1) // the author's own notes may hold links
	md = regexp.MustCompile("(?s)```\n.*?\n```").ReplaceAllString(md, "")
	if strings.Contains(md, "<img") || strings.Contains(md, "](http") || strings.Contains(md, "][") {
		t.Errorf("text became markup in Markdown:\n%.600s", md)
	}
}

// Views are also read from scripts and imported projects, so their sizes and
// indices need not fit together. Drawing them must end, and not crash.
func TestBrokenViewsDoNotCrash(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		big := 1 << 32
		for _, f := range []op.Field{{Nx: big, Ny: big}, {Nx: big, Ny: 1 << 31, Values: []float64{1}}, {Nx: -1, Ny: -1}, {Nx: 1, Ny: 1, Values: []float64{math.NaN()}},
			{Nx: 2, Ny: 1, Dx: math.Inf(1), Dy: 1e-300, Values: []float64{1, 2}, U: []float64{1}, V: []float64{}}} {
			FieldSVG("x", &f)
		}
		for _, m := range []op.Mesh{{Positions: []float64{0, 0}, Triangles: []int{0, 1, 2}}, {Positions: []float64{0, 0, 0}, Triangles: []int{0, -1, 7}}, {Positions: []float64{0, 0, 0}, Triangles: []int{0, 0}},
			{Positions: []float64{0, 0, 0, 1, 1, 1, 2, 3, 4}, Triangles: []int{0, 1, 2}, Scalars: []op.Scalar{{Values: []float64{1}}}, Displacement: []float64{1}}} {
			MeshSVG("x", &m)
		}
		inf, nan := math.Inf(1), math.NaN()
		for _, sc := range []op.Scene{{}, {Bodies: []op.SceneBody{{}}}, {Time: []float64{0, 1}, Bodies: []op.SceneBody{{Pos: []float64{1}, Quat: []float64{0, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "box"}, {Type: "what"}, {Type: "mesh"}}}}},
			{Time: []float64{0}, Bodies: []op.SceneBody{{Pos: []float64{nan, inf, 0}, Geoms: []op.SceneGeom{{Type: "sphere", Size: []float64{1}}}}}},
			{Time: []float64{0}, Bodies: []op.SceneBody{{Pos: []float64{1e300, -1e300, 0}, Quat: []float64{nan, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "cylinder", Size: []float64{inf}}, {Type: "plane"}, {Type: "capsule", Size: []float64{1e-300, 1}}}}}},
			{Time: []float64{0}, Bodies: []op.SceneBody{{Pos: []float64{1e9, 0, 0}, Quat: []float64{1, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "plane"}, {Type: "mesh", Mesh: &op.Mesh{Positions: []float64{0, 0, 0, 1, 1, 1}, Triangles: []int{0, 1, 2, 0, -1, 1, 0, 1, 1}}}, {Type: "box", Size: []float64{1e-6}}}}},
				Paths: []op.ScenePath{{Points: []float64{0, 0, 0, inf, 0, 0, 1, 1}}}, Markers: []op.SceneMarker{{Radius: 1e300}}}} {
			SceneStill(&sc, 7)
			ScenePoses(&sc)
		}
		for _, a := range []op.Anim{{}, {Time: []float64{0}, Shapes: []op.Shape{{Kind: "rect"}, {Kind: "circle", Frames: []jsonx.Floats{{}}}, {Kind: "segment", Frames: []jsonx.Floats{{1}}}, {Kind: "polyline", Frames: []jsonx.Floats{{1, 2, 3}}}}}} {
			AnimSVG("x", &a)
		}
		for _, s := range []op.Series{{X: []float64{0, 1}}, {X: []float64{math.NaN()}, Y: []float64{1, 2, 3}}, op.Line("l", []float64{-1e308, 1e308}, []float64{-1e308, 1e308}), op.Line("l", []float64{1, 1}, []float64{5e-324, 5e-324})} {
			for _, log := range []bool{false, true} {
				PlotSVG("x", &op.Plot{X: op.Axis{Log: log}, Y: op.Axis{Log: log}, Series: []op.Series{s}})
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("drawing does not end")
	}
}

// A red ball in front of and above a blue one, on the ground.
func TestSceneStill(t *testing.T) {
	ball := func(name string, pos []float64, rgba []float64) op.SceneBody {
		return op.SceneBody{Name: name, Mass: 1, Pos: pos, Quat: []float64{1, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "sphere", Size: []float64{0.2}, RGBA: rgba}}}
	}
	s := &op.Scene{Time: []float64{0, 1}, Bodies: []op.SceneBody{
		{Name: "world", Pos: []float64{0, 0, 0}, Quat: []float64{1, 0, 0, 0}, Geoms: []op.SceneGeom{{Type: "plane"}}},
		ball("red", []float64{1, -1, 1, 1, -1, 0.5}, []float64{1, 0, 0, 1}), ball("blue", []float64{-1, 1, 0.2}, []float64{0, 0, 1, 1})}}
	raw := SceneStill(s, 1)
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != stillW || b.Dy() != stillH || len(raw) > 60<<10 {
		t.Fatalf("%v, %d bytes", b, len(raw))
	}
	// Where the middle of each ball must be: nothing hides the red one.
	centre := map[string]int{}
	for y := range stillH {
		for x := range stillW {
			switch r, g, b, _ := img.At(x, y).RGBA(); {
			case r > 0x6000 && g < 0x2000 && b < 0x2000:
				centre["red"]++
			case b > 0x6000 && g < 0x2000 && r < 0x2000:
				centre["blue"]++
			}
		}
	}
	if centre["red"] < 200 || centre["blue"] < 200 || math.Abs(float64(centre["red"]-centre["blue"])) > 0.2*float64(centre["red"]) {
		t.Errorf("balls of one size cover %v pixels", centre)
	}
	table := ScenePoses(s)
	if len(table.Rows) != 3 || table.Rows[1][4] != "1.0000, -1.0000, 0.5000" {
		t.Errorf("poses %v", table.Rows)
	}
	if got := rpy([4]float64{math.Cos(0.25), 0, 0, math.Sin(0.25)}); math.Abs(got[2]-0.5*180/math.Pi) > 1e-9 || math.Abs(got[0])+math.Abs(got[1]) > 1e-9 {
		t.Errorf("yaw of 0.5 rad reads as %v", got)
	}
}

// A chain is reported with its stages, a sweep with the checks of each run,
// and neither part appears a second time by itself.
func TestPartsAreReportedOnce(t *testing.T) {
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	save := func(r jobs.Record) {
		at = at.Add(time.Second)
		r.Format, r.Operation, r.Status, r.Created = jobs.Format, "x", jobs.Succeeded, at
		if err := jsonx.WriteFile(filepath.Join(p.Root, "runs", r.ID, "run.json"), r, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string) []checks.Outcome {
		return []checks.Outcome{{Name: name, Status: "pass", Expected: "<= 2", Actual: "1", Error: "50 %", Source: "a book"}}
	}
	save(jobs.Record{ID: "chain", Title: "Chain", Study: "c", Kind: "pipeline", Children: []string{"c1", "c2"}, Metrics: map[string]op.Metric{"sim.a": {Value: 1}}})
	save(jobs.Record{ID: "c1", Title: "Motion", Study: "c", Parent: "chain", Checks: check("first")})
	save(jobs.Record{ID: "c2", Title: "Stress", Study: "c", Parent: "chain", Checks: check("second")})
	save(jobs.Record{ID: "sweep", Title: "Sweep", Study: "s", Kind: "sweep", Children: []string{"s1"}})
	save(jobs.Record{ID: "s1", Title: "Point", Study: "s", Parent: "sweep", Point: &jobs.SweepPoint{Value: "7 kg"}, Checks: check("load")})
	md, _, err := Build(p, Options{Title: "T"})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]int{"## Chain": 1, "## Motion": 1, "## Stress": 1, "## Sweep": 1, "## Point": 0, "| first |": 1, "| second |": 1, "| 7 kg | load | PASS |": 1, "sim.a": 0, "50 %": 0} {
		if n := strings.Count(md, text); n != want {
			t.Errorf("%q appears %d times, not %d", text, n, want)
		}
	}
	if t.Failed() {
		t.Log(md)
	}
}
