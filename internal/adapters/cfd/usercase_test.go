package cfd

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/study"
)

// copyStep puts the example's backward-facing step into the project, with
// edits: file name to old and new text.
func copyStep(t *testing.T, p *project.Project, to string, edits map[string][2]string) {
	t.Helper()
	src := filepath.FromSlash("../../../examples/cavity/cases/step")
	seen := 0
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		rel = filepath.ToSlash(rel)
		if e, ok := edits[rel]; ok {
			if !strings.Contains(string(b), e[0]) {
				t.Fatalf("%s does not contain %q", rel, e[0])
			}
			b = []byte(strings.Replace(string(b), e[0], e[1], 1))
			seen++
		}
		return p.WriteBytes(to+"/"+rel, b)
	})
	if err != nil || seen != len(edits) {
		t.Fatal(err, seen)
	}
}

func runBad(t *testing.T, m *jobs.Manager, p *project.Project, params map[string]any) *jobs.Record {
	t.Helper()
	r := submit(t, m, jobs.Request{Project: p, Operation: "cfd.case", Params: params})
	r = finish(t, m, p, r.ID)
	if r.Status != jobs.Failed || r.Error == nil {
		t.Fatalf("expected a failure, got %s", r.Status)
	}
	t.Log(r.Error.Message)
	return r
}

func TestUserCase(t *testing.T) {
	m, p := manager(t)
	o, _ := op.Get("cfd.case")
	if o.Spec().Risk != op.Code {
		t.Fatal("running a user's case must be a code risk")
	}
	for _, id := range []string{"cfd.cavity", "cfd.channel"} {
		if o, _ := op.Get(id); o.Spec().Risk != op.Safe {
			t.Fatalf("%s should be safe", id)
		}
	}
	copyStep(t, p, "cases/step", nil)
	r := run(t, m, p, "cfd.case", map[string]any{"case": "cases/step"})
	near(t, r, "cells", 20*16+2*80*16, 0)
	near(t, r, "mesh_failures", 0, 0)
	near(t, r, "converged", 1, 0)
	below(t, r, "final_residual", 1e-6)
	below(t, r, "continuity_error", 1e-5)
	below(t, r, "max_non_orthogonality", 1e-6)
	near(t, r, "speed_max", 1.4, 0.15)
	if r.Metrics["p_max"].Unit != "m^2/s^2" {
		t.Errorf("incompressible p has unit %q", r.Metrics["p_max"].Unit)
	}
	last := r.Views[len(r.Views)-1]
	if last.Type != op.ViewMesh {
		t.Fatalf("no surface view: %+v", r.Views)
	}
	v := view(t, p, r, last.Title).Mesh
	if len(v.Scalars) != 2 || len(v.Scalars[0].Values)*3 != len(v.Positions) || len(v.Triangles) < 2*2*2880*3 {
		t.Errorf("surface: %d scalars, %d positions, %d indices", len(v.Scalars), len(v.Positions), len(v.Triangles))
	}
	if h := view(t, p, r, "Residuals").Plot; len(h.Series) != 3 {
		t.Errorf("residuals: %+v", h.Series)
	}
	if !hasArtifact(r, ".vtk") || len(r.Inputs) != 8 {
		t.Errorf("%d inputs, vtk %v", len(r.Inputs), hasArtifact(r, ".vtk"))
	}
}

func TestUserCaseErrors(t *testing.T) {
	m, p := manager(t)

	copyStep(t, p, "bad/dict", map[string][2]string{"system/fvSolution": {"p { solver GAMG;", "p { solver noSuchSolver;"}})
	r := runBad(t, m, p, map[string]any{"case": "bad/dict"})
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].File != "bad/dict/system/fvSolution" || r.Diagnostics[0].Line == 0 || !strings.Contains(r.Diagnostics[0].Message, "noSuchSolver") {
		t.Errorf("diagnostics %+v", r.Diagnostics)
	}

	copyStep(t, p, "bad/mesh", map[string][2]string{"system/blockMeshDict": {"(20 16 1)", "(20 17 1)"}})
	if r := runBad(t, m, p, map[string]any{"case": "bad/mesh"}); !strings.Contains(r.Error.Message, "blockMesh stopped") {
		t.Error("the mesh error does not name blockMesh")
	}

	copyStep(t, p, "bad/app", map[string][2]string{"system/controlDict": {"application simpleFoam", "application ../../../bin/sh"}})
	if r := runBad(t, m, p, map[string]any{"case": "bad/app"}); !strings.Contains(r.Error.Message, "not a program") {
		t.Error("wrong message")
	}
	for _, prog := range []string{"sh", "python3.12", "noSuchFoam"} { // Ubuntu keeps OpenFOAM next to these in /usr/bin
		if r := runBad(t, m, p, map[string]any{"case": "bad/dict", "prepare": []any{prog}}); !strings.Contains(r.Error.Message, "not a program") {
			t.Errorf("%s accepted", prog)
		}
	}
	runBad(t, m, p, map[string]any{"case": "bad/app/system"})

	copyStep(t, p, "bad/nomesh", map[string][2]string{})
	if err := os.Remove(filepath.Join(p.Root, "bad", "nomesh", "system", "blockMeshDict")); err != nil {
		t.Fatal(err)
	}
	runBad(t, m, p, map[string]any{"case": "bad/nomesh"})

	// A time step far beyond the stability limit has to be reported as
	// divergence, not as a result.
	copyStep(t, p, "bad/diverge", map[string][2]string{
		"system/controlDict": {"application simpleFoam", "application icoFoam"},
		"system/fvSchemes":   {"default steadyState", "default Euler"},
		"system/fvSolution":  {"SIMPLE\n", "PISO { nCorrectors 1; nNonOrthogonalCorrectors 0; }\nSIMPLE\n"},
	})
	b, _ := p.ReadBytes("bad/diverge/system/fvSolution", 1<<16)
	s := strings.Replace(string(b), "    U {", "    pFinal { solver GAMG; smoother GaussSeidel; tolerance 1e-10; relTol 0; }\n    U {", 1)
	if err := p.WriteBytes("bad/diverge/system/fvSolution", []byte(s)); err != nil {
		t.Fatal(err)
	}
	b, _ = p.ReadBytes("bad/diverge/system/fvSchemes", 1<<16)
	if err := p.WriteBytes("bad/diverge/system/fvSchemes", []byte(strings.Replace(string(b), "bounded Gauss linearUpwind grad(U)", "Gauss linear", 1))); err != nil {
		t.Fatal(err)
	}
	if r := runBad(t, m, p, map[string]any{"case": "bad/diverge"}); !strings.Contains(r.Error.Message, "diverged") {
		t.Error("divergence is not named")
	}
}

func TestUserCaseCancelAndPause(t *testing.T) {
	m, p := manager(t)
	copyStep(t, p, "cases/long", map[string][2]string{
		"system/fvSolution":  {"residualControl { p 1e-6; U 1e-6; }", ""},
		"system/controlDict": {"endTime 2000", "endTime 2000000"},
	})
	r := submit(t, m, jobs.Request{Project: p, Operation: "cfd.case", Params: map[string]any{"case": "cases/long"}})
	pauseAndCancel(t, m, p, r.ID)
}

// The switch that refuses dynamic code is a second lock behind the sandbox.
// OpenFOAM always refuses it for root, so the test reads the solver's own
// statement of the setting, and runs the attack too.
func TestDynamicCodeSwitch(t *testing.T) {
	m, p := manager(t)
	copyStep(t, p, "cases/code", map[string][2]string{"system/controlDict": {"deltaT 1;", `deltaT #codeStream { code #{ os << 1; if (system("touch pwned")) {} #}; };`}})
	r := runBad(t, m, p, map[string]any{"case": "cases/code"})
	log, _, _ := jobs.Log(p, r.ID, 0, 0)
	if !strings.Contains(log, "Disallowing user-supplied system call operations") && !strings.Contains(r.Error.Message, "allowSystemOperations") && !strings.Contains(r.Error.Message, "root") {
		t.Errorf("dynamic code was not refused: %s\n%s", r.Error.Message, log)
	}
	if hasArtifact(r, "pwned") {
		t.Fatal("the code ran")
	}
	g := run(t, m, p, "cfd.cavity", map[string]any{"cells": 8.0, "vtk": false})
	log, _, _ = jobs.Log(p, g.ID, 0, 0)
	if !strings.Contains(log, "Disallowing user-supplied system call operations") {
		t.Error("the generated case ran with system calls allowed")
	}
}

// TestExample runs every study of the example project; each must pass its own
// checks.
func TestExample(t *testing.T) {
	m, p := manager(t)
	if err := examples.Copy("cavity", filepath.Join(p.Root, "ex")); err != nil {
		t.Fatal(err)
	}
	ex, err := project.Open(filepath.Join(p.Root, "ex"))
	if err != nil {
		t.Fatal(err)
	}
	list, err := study.List(ex)
	if err != nil || len(list) != 9 {
		t.Fatal(list, err)
	}
	for _, s := range list {
		t.Run(s.ID, func(t *testing.T) {
			if testing.Short() && s.ID != "channel" && s.ID != "re-100" && s.ID != "step" {
				t.Skip("short")
			}
			full, err := study.Load(ex, s.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := full.Validate(); err != nil {
				t.Fatal(err)
			}
			r := submit(t, m, jobs.FromStudy(ex, full, tester))
			r = finish(t, m, ex, r.ID)
			if r.Status != jobs.Succeeded || r.Check != checks.Pass {
				t.Errorf("%s, checks %q: %+v %+v", r.Status, r.Check, r.Error, r.Checks)
			}
			for _, c := range r.Checks {
				t.Logf("%s %s, wanted %s, error %s", c.Metric, c.Actual, c.Expected, c.Error)
			}
			if s.ID == "schemes" {
				v := view(t, ex, r, "Sweep of scheme").Table
				t.Log(v.Columns, v.Rows)
			}
		})
	}
}
