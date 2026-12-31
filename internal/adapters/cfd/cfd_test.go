package cfd

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

var tester = jobs.Actor{Kind: "person", Via: "test"}

func manager(t *testing.T) (*jobs.Manager, *project.Project) {
	t.Helper()
	reg := tools.NewRegistry()
	tool, err := reg.Find(toolID)
	if err != nil {
		t.Skip(err)
	}
	t.Logf("OpenFOAM %s at %s", tool.Version, tool.Path)
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "CFD", "")
	if err != nil {
		t.Fatal(err)
	}
	m := jobs.NewManager(events.NewHub(), reg, sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return m, p
}

func submit(t *testing.T, m *jobs.Manager, req jobs.Request) *jobs.Record {
	t.Helper()
	req.Actor = tester
	r, err := m.Submit(req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func finish(t *testing.T, m *jobs.Manager, p *project.Project, id string) *jobs.Record {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	r, err := m.Wait(ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	if !jobs.Terminal(r.Status) {
		t.Fatalf("run still %s", r.Status)
	}
	t.Logf("%s: %s in %.1f s, sandbox %s", r.Title, r.Status, r.Finished.Sub(r.Started).Seconds(), r.Sandbox)
	return r
}

func run(t *testing.T, m *jobs.Manager, p *project.Project, id string, params map[string]any) *jobs.Record {
	t.Helper()
	r := submit(t, m, jobs.Request{Project: p, Operation: id, Params: params})
	r = finish(t, m, p, r.ID)
	if r.Status != jobs.Succeeded {
		log, _, _ := jobs.Log(p, r.ID, -1, 3000)
		t.Fatalf("%s: %+v\n%s", r.Status, r.Error, log)
	}
	return r
}

func metric(t *testing.T, r *jobs.Record, name string) float64 {
	t.Helper()
	v, ok := r.Metrics[name]
	if !ok {
		t.Fatalf("no metric %s in %v", name, r.Metrics)
	}
	return float64(v.Value)
}

func near(t *testing.T, r *jobs.Record, name string, want, tol float64) {
	t.Helper()
	if got := metric(t, r, name); !(math.Abs(got-want) <= tol) {
		t.Errorf("%s = %g, want %g within %g", name, got, want, tol)
	}
}

func below(t *testing.T, r *jobs.Record, name string, limit float64) {
	t.Helper()
	if got := metric(t, r, name); !(got < limit) {
		t.Errorf("%s = %g, want below %g", name, got, limit)
	}
}

func view(t *testing.T, p *project.Project, r *jobs.Record, title string) *op.View {
	t.Helper()
	for _, ref := range r.Views {
		if ref.Title == title {
			v, err := jobs.LoadView(p, r.ID, ref.Index, 0)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatalf("no view %q in %v", title, r.Views)
	return nil
}

func hasArtifact(r *jobs.Record, suffix string) bool {
	for _, a := range r.Artifacts {
		if strings.HasSuffix(a.Path, suffix) && a.Bytes > 0 {
			return true
		}
	}
	return false
}
