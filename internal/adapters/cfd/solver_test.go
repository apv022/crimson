package cfd

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/project"
)

// The example's studies, run by TestExample, repeat this at Re 400 and 1000 and
// add the grid convergence studies.
//
// 0.01 is 1 % of the lid speed, against Ghia's u. Ghia's v is less accurate:
// its extremes differ from Marchi et al. by up to 0.0116, so v gets 0.015.
// Marchi et al. get 2 % of the value, for the error of these grids.
func TestCavity(t *testing.T) {
	m, p := manager(t)
	for _, c := range []struct{ re, cells float64 }{{100, 64}} {
		t.Run(fmt.Sprint(c.re), func(t *testing.T) {
			r := run(t, m, p, "cfd.cavity", map[string]any{"re": c.re, "cells": c.cells})
			ref := references[c.re]
			near(t, r, "converged", 1, 0)
			below(t, r, "final_residual", 1e-6)
			below(t, r, "continuity_error", 1e-6)
			below(t, r, "ghia_u_max", 0.01)
			below(t, r, "ghia_v_max", 0.015)
			near(t, r, "psi_min", ref.marchi.psi, 0.02*math.Abs(ref.marchi.psi))
			near(t, r, "u_min", ref.marchi.u, 0.02*math.Abs(ref.marchi.u))
			near(t, r, "v_min", ref.marchi.v, 0.02*math.Abs(ref.marchi.v))
			near(t, r, "v_max", ref.marchi.vmax, 0.02*ref.marchi.vmax)
			near(t, r, "vortex_x", ref.x, 0.01)
			near(t, r, "vortex_y", ref.y, 0.01)
			t.Logf("u max diff %.4f rms %.4f, v max diff %.4f rms %.4f, psi %.6f", metric(t, r, "ghia_u_max"), metric(t, r, "ghia_u_rms"), metric(t, r, "ghia_v_max"), metric(t, r, "ghia_v_rms"), metric(t, r, "psi_min"))
			if len(r.Solvers) != 1 || r.Solvers[0].Version == "" {
				t.Errorf("solver not recorded: %+v", r.Solvers)
			}
			f := view(t, p, r, "Speed and velocity").Field
			if n := int(c.cells * c.cells); len(f.Values) != n || len(f.U) != n || len(f.V) != n || f.Nx != int(c.cells) {
				t.Errorf("speed field is %d x %d with %d values", f.Nx, f.Ny, len(f.Values))
			}
			// The lid drags the top row to the right, the return flow runs left.
			if f.U[len(f.U)-f.Nx/2] <= 0 || f.U[f.Nx*f.Ny/4+f.Nx/2] >= 0 {
				t.Error("the velocity field is upside down")
			}
			if s := view(t, p, r, "Streamfunction").Field; len(s.Values) != (int(c.cells)+1)*(int(c.cells)+1) {
				t.Errorf("streamfunction has %d values", len(s.Values))
			}
			if h := view(t, p, r, "Residuals").Plot; len(h.Series) != 3 || !h.Y.Log || len(h.Series[0].X) != int(metric(t, r, "iterations")) {
				t.Errorf("residual history: %d series", len(h.Series))
			}
			if u := view(t, p, r, "u on the vertical centreline").Plot; len(u.Series) != 2 || len(u.Series[1].X) != 17 {
				t.Error("no benchmark points in the u plot")
			}
			for _, a := range []string{".vtk", "centreline-u.csv", "system/controlDict"} {
				if !hasArtifact(r, a) {
					t.Errorf("no %s among the files", a)
				}
			}
		})
	}
}

// Dimensional parameters must not change the dimensionless answer.
func TestCavityScaling(t *testing.T) {
	m, p := manager(t)
	a := run(t, m, p, "cfd.cavity", map[string]any{"cells": 24.0, "tolerance": 1e-8, "vtk": false})
	b := run(t, m, p, "cfd.cavity", map[string]any{"cells": 24.0, "tolerance": 1e-8, "side": "1 mm", "speed": "10 cm/s"})
	for _, n := range []string{"psi_min", "u_min", "v_max", "ghia_u_rms"} {
		near(t, b, n, metric(t, a, n), 1e-5)
	}
	if hasArtifact(a, ".vtk") || !hasArtifact(b, ".vtk") {
		t.Error("the vtk switch does not work")
	}
}

func TestCavityTransientReachesSteadySolution(t *testing.T) {
	m, p := manager(t)
	params := map[string]any{"cells": 32.0, "tolerance": 1e-6}
	s := run(t, m, p, "cfd.cavity", params)
	params["method"] = "transient"
	tr := run(t, m, p, "cfd.cavity", params)
	near(t, tr, "converged", 1, 0)
	near(t, tr, "psi_min", metric(t, s, "psi_min"), 1e-3)
	near(t, tr, "u_min", metric(t, s, "u_min"), 1e-3)
	below(t, tr, "ghia_u_max", 0.01)
	below(t, tr, "courant_max", 0.5+1e-9)
	if v := view(t, p, tr, "Vortex strength over time").Plot; len(v.Series[0].X) != int(metric(t, tr, "end_time")) {
		t.Error("the time history does not match the time reached")
	}
	// Stopping early is reported, not hidden.
	params["end_time"] = 2.0
	early := run(t, m, p, "cfd.cavity", params)
	near(t, early, "converged", 0, 0)
	near(t, early, "end_time", 2, 0)
	if len(early.Warnings) == 0 {
		t.Error("no warning about stopping early")
	}
}

func TestCavityIterationLimitAndMissingReference(t *testing.T) {
	m, p := manager(t)
	r := run(t, m, p, "cfd.cavity", map[string]any{"re": 250.0, "cells": 16.0, "max_iterations": 20.0})
	near(t, r, "converged", 0, 0)
	near(t, r, "iterations", 20, 0)
	if _, ok := r.Metrics["ghia_u_rms"]; ok {
		t.Error("compared Re 250 with benchmark data")
	}
	if len(r.Warnings) != 2 {
		t.Errorf("warnings: %q", r.Warnings)
	}
}

// On a uniform grid the finite-volume equations of developed channel flow
// have an exact solution of their own: central differences reproduce a
// parabola except in the half cell at the wall, which lowers the pressure
// gradient by the factor 1 + 2/n^2 for the same mean speed.
func TestChannelAgainstExactSolutions(t *testing.T) {
	m, p := manager(t)
	for _, inlet := range []string{"uniform", "developed"} {
		for _, n := range []float64{10, 20} {
			r := run(t, m, p, "cfd.channel", map[string]any{"cells": n, "inlet": inlet})
			near(t, r, "converged", 1, 0)
			near(t, r, "reynolds", 20, 1e-9)
			near(t, r, "pressure_gradient_exact", 240, 1e-9)
			near(t, r, "pressure_gradient", 240/(1+2/(n*n)), 240*1e-5)
			near(t, r, "friction", 96, 96*0.021)
			near(t, r, "peak_ratio", 1.5, 0.02)
			below(t, r, "profile_rms", 0.012)
			below(t, r, "continuity_error", 1e-6)
			if _, ok := r.Metrics["entrance_length"]; ok != (inlet == "uniform") {
				t.Error("entrance length reported for the wrong inlet")
			}
			if len(r.Warnings) != 0 {
				t.Errorf("warnings %q", r.Warnings)
			}
		}
	}
	short := run(t, m, p, "cfd.channel", map[string]any{"cells": 10.0, "length_ratio": 4.0, "speed": "0.3 m/s"})
	if len(short.Warnings) == 0 || !strings.Contains(strings.Join(short.Warnings, " "), "developing") {
		t.Errorf("no warning about undeveloped flow: %q", short.Warnings)
	}
}

func TestBadParameters(t *testing.T) {
	m, p := manager(t)
	for _, c := range []struct {
		op     string
		params map[string]any
	}{
		{"cfd.cavity", map[string]any{"re": -1.0}},
		{"cfd.cavity", map[string]any{"cells": 4096.0}},
		{"cfd.cavity", map[string]any{"scheme": "linear; } functions { x { type coded; } }"}},
		{"cfd.cavity", map[string]any{"speed": "1; #calc"}},
		{"cfd.channel", map[string]any{"height": "0 mm"}},
		{"cfd.channel", map[string]any{"viscosity": "1 Pa"}},
		{"cfd.case", map[string]any{}},
		{"cfd.case", map[string]any{"case": "../outside"}},
	} {
		if r, err := m.Submit(jobs.Request{Project: p, Operation: c.op, Params: c.params, Actor: tester}); err == nil {
			t.Errorf("%s accepted %v as run %s", c.op, c.params, r.ID)
		}
	}
}

func TestCavityCancelAndPause(t *testing.T) {
	m, p := manager(t)
	r := submit(t, m, jobs.Request{Project: p, Operation: "cfd.cavity", Params: map[string]any{"re": 1000.0, "cells": 256.0, "tolerance": 1e-10}})
	pauseAndCancel(t, m, p, r.ID)
}

// pauseAndCancel waits for the solver to iterate, checks that pausing stops
// the output and resuming continues it, then cancels.
func pauseAndCancel(t *testing.T, m *jobs.Manager, p *project.Project, id string) {
	t.Helper()
	size := func() int64 {
		_, end, err := jobs.Log(p, id, -1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		r, err := m.Get(p, id)
		if err != nil {
			t.Fatal(err)
		}
		if jobs.Terminal(r.Status) {
			t.Fatalf("finished too early: %s %+v", r.Status, r.Error)
		}
		if strings.Contains(r.Message, "residual") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress reported")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := m.Pause(p, id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	a := size()
	time.Sleep(1500 * time.Millisecond)
	if b := size(); a != b {
		t.Errorf("the log grew from %d to %d while paused", a, b)
	}
	if err := m.Resume(p, id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if b := size(); a == b {
		t.Error("the log did not grow after resuming")
	}
	start := time.Now()
	if err := m.Cancel(p, id); err != nil {
		t.Fatal(err)
	}
	r := finish(t, m, p, id)
	if r.Status != jobs.Cancelled || time.Since(start) > 10*time.Second {
		t.Fatalf("%s after %s: %+v", r.Status, time.Since(start), r.Error)
	}
}
