// Package adaptertest runs operations through the real job manager in tests.
package adaptertest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

// Bench is a project with a job manager.
type Bench struct {
	T       *testing.T
	Manager *jobs.Manager
	Project *project.Project
}

// New makes an empty project.
func New(t *testing.T) *Bench {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	m := jobs.NewManager(events.NewHub(), tools.NewRegistry(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return &Bench{T: t, Manager: m, Project: p}
}

// Need skips the test unless everything the operation needs is installed.
func (b *Bench) Need(operation string) {
	b.T.Helper()
	o, ok := op.Get(operation)
	if !ok {
		b.T.Fatalf("no operation %q", operation)
	}
	if missing := b.Manager.Missing(o.Spec()); len(missing) > 0 {
		b.T.Skip(strings.Join(missing, "; "))
	}
}

// Write puts files in the project: name, text, name, text...
func (b *Bench) Write(files ...string) {
	b.T.Helper()
	for i := 0; i < len(files); i += 2 {
		if err := b.Project.WriteBytes(files[i], []byte(files[i+1])); err != nil {
			b.T.Fatal(err)
		}
	}
}

// Submit starts a run.
func (b *Bench) Submit(operation string, params map[string]any) *jobs.Record {
	b.T.Helper()
	r, err := b.Manager.Submit(jobs.Request{Project: b.Project, Operation: operation, Params: params, Actor: jobs.Actor{Kind: "person", Via: "test"}, Timeout: 3 * time.Minute})
	if err != nil {
		b.T.Fatal(err)
	}
	return r
}

// Wait returns the finished run.
func (b *Bench) Wait(id string) *jobs.Record {
	b.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	r, err := b.Manager.Wait(ctx, b.Project, id)
	if err != nil {
		b.T.Fatal(err)
	}
	if !jobs.Terminal(r.Status) {
		b.T.Fatalf("still %s", r.Status)
	}
	return r
}

// Run runs an operation to its end and expects the given status.
func (b *Bench) Run(status, operation string, params map[string]any) *jobs.Record {
	b.T.Helper()
	b.Need(operation)
	r := b.Wait(b.Submit(operation, params).ID)
	if r.Status != status {
		b.T.Fatalf("%s %s: %s, not %s: %+v\n%s", operation, r.ID, r.Status, status, r.Error, b.Log(r))
	}
	return r
}

// Log returns a run's log.
func (b *Bench) Log(r *jobs.Record) string {
	text, _, _ := jobs.Log(b.Project, r.ID, 0, 1<<20)
	return text
}

// Artifact reads a file a run left.
func (b *Bench) Artifact(r *jobs.Record, name string) []byte {
	b.T.Helper()
	data, err := os.ReadFile(filepath.Join(b.Project.Root, "runs", r.ID, "work", filepath.FromSlash(name)))
	if err != nil {
		b.T.Fatal(err)
	}
	return data
}

// View loads one of a run's views by title.
func (b *Bench) View(r *jobs.Record, title string) *op.View {
	b.T.Helper()
	for _, v := range r.Views {
		if v.Title == title {
			full, err := jobs.LoadView(b.Project, r.ID, v.Index, 0)
			if err != nil {
				b.T.Fatal(err)
			}
			return full
		}
	}
	b.T.Fatalf("no view %q in %+v", title, r.Views)
	return nil
}

// Metric returns a metric's value, failing when it is absent.
func (b *Bench) Metric(r *jobs.Record, name string) float64 {
	b.T.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		b.T.Fatalf("no metric %q in %v", name, r.Metrics)
	}
	return float64(m.Value)
}

// Diagnostic finds a diagnostic whose message contains text.
func (b *Bench) Diagnostic(r *jobs.Record, text string) op.Diagnostic {
	b.T.Helper()
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, text) {
			return d
		}
	}
	b.T.Fatalf("no diagnostic %q in %+v\n%s", text, r.Diagnostics, b.Log(r))
	return op.Diagnostic{}
}

// Example copies a built-in example and runs every study in it. Each must
// succeed with all its checks passing.
func Example(t *testing.T, id string) (*Bench, map[string]*jobs.Record) {
	t.Helper()
	b := New(t)
	dir := filepath.Join(t.TempDir(), id)
	if err := examples.Copy(id, dir); err != nil {
		t.Fatal(err)
	}
	p, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b.Project = p
	files, _ := filepath.Glob(filepath.Join(dir, "studies", "*.json"))
	if len(files) == 0 {
		t.Fatal("no studies")
	}
	runs := map[string]*jobs.Record{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s, err := study.Parse(data)
		if err != nil {
			t.Fatal(f, err)
		}
		s.ID = strings.TrimSuffix(filepath.Base(f), ".json")
		b.Need(s.Operation)
		r, err := b.Manager.Submit(jobs.FromStudy(p, s, jobs.Actor{Kind: "person", Via: "test"}))
		if err != nil {
			t.Fatal(f, err)
		}
		r = b.Wait(r.ID)
		if r.Status != jobs.Succeeded || len(s.Checks) > 0 && r.Check != checks.Pass {
			t.Errorf("%s: %s, checks %q, %+v\n%+v\n%s", s.ID, r.Status, r.Check, r.Error, r.Checks, b.Log(r))
		}
		runs[s.ID] = r
	}
	return b, runs
}
