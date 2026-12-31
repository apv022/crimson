// Package optest runs operations through the job manager in tests, the way
// the workbench does, and compares metrics with reference values.
package optest

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

// Tools is shared so that interpreters are probed once per test binary.
var Tools = sync.OnceValue(tools.NewRegistry)

// P is shorthand for parameters.
type P = map[string]any

// Bench is a project with a job manager.
type Bench struct {
	T       *testing.T
	Manager *jobs.Manager
	Project *project.Project
}

// New creates an empty project.
func New(t *testing.T) *Bench {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	return Open(t, p)
}

// Open wraps an existing project.
func Open(t *testing.T, p *project.Project) *Bench {
	m := jobs.NewManager(events.NewHub(), Tools(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return &Bench{T: t, Manager: m, Project: p}
}

// File writes a project file.
func (b *Bench) File(path, text string) *Bench {
	b.T.Helper()
	if err := b.Project.WriteBytes(path, []byte(text)); err != nil {
		b.T.Fatal(err)
	}
	return b
}

// Submit starts an operation, skipping the test when its tool is missing.
func (b *Bench) Submit(id string, params P) *jobs.Record {
	b.T.Helper()
	o, ok := op.Get(id)
	if !ok {
		b.T.Fatalf("no operation %s", id)
	}
	if missing := b.Manager.Missing(o.Spec()); len(missing) > 0 {
		b.T.Skipf("%s: %s", id, strings.Join(missing, "; "))
	}
	r, err := b.Manager.Submit(jobs.Request{Project: b.Project, Operation: id, Params: params, Actor: jobs.Actor{Kind: "person", Via: "test"}})
	if err != nil {
		b.T.Fatalf("%s: %v", id, err)
	}
	return r
}

// Wait blocks until the run is final.
func (b *Bench) Wait(id string) *jobs.Record {
	b.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r, err := b.Manager.Wait(ctx, b.Project, id)
	if err != nil {
		b.T.Fatal(err)
	}
	if !jobs.Terminal(r.Status) {
		b.T.Fatalf("run still %s", r.Status)
	}
	return r
}

// Run runs an operation that must succeed.
func (b *Bench) Run(id string, params P) *jobs.Record {
	b.T.Helper()
	r := b.Wait(b.Submit(id, params).ID)
	if r.Status != jobs.Succeeded {
		log, _, _ := jobs.Log(b.Project, r.ID, 0, 0)
		b.T.Fatalf("%s: %s %+v\n%s", id, r.Status, r.Error, log)
	}
	return r
}

// Fail runs an operation that must fail with a message containing text.
func (b *Bench) Fail(id string, params P, text string) *jobs.Record {
	b.T.Helper()
	r := b.Wait(b.Submit(id, params).ID)
	if r.Status == jobs.Succeeded {
		b.T.Fatalf("%s %v should fail with %q", id, params, text)
	}
	if r.Error == nil || !strings.Contains(r.Error.Message, text) {
		b.T.Fatalf("%s: error %+v does not mention %q", id, r.Error, text)
	}
	return r
}

// View loads the first view of a type whose title starts with title.
func (b *Bench) View(r *jobs.Record, kind, title string) *op.View {
	b.T.Helper()
	for _, ref := range r.Views {
		if ref.Type == kind && strings.HasPrefix(ref.Title, title) {
			v, err := jobs.LoadView(b.Project, r.ID, ref.Index, 0)
			if err != nil {
				b.T.Fatal(err)
			}
			return v
		}
	}
	b.T.Fatalf("no %s view %q in %+v", kind, title, r.Views)
	return nil
}

// Near checks a metric against a reference with an absolute tolerance.
func (b *Bench) Near(r *jobs.Record, metric string, want, tol float64, unit string) {
	b.T.Helper()
	m, ok := r.Metrics[metric]
	if !ok {
		b.T.Errorf("no metric %s in %v", metric, r.Metrics)
		return
	}
	got := float64(m.Value)
	if !(math.Abs(got-want) <= tol) || m.Unit != unit {
		b.T.Errorf("%s = %.12g %s, want %.12g %s within %g", metric, got, m.Unit, want, unit, tol)
	}
}

// Studies runs every study of a project and requires all checks to pass.
func (b *Bench) Studies() {
	b.T.Helper()
	list, err := study.List(b.Project)
	if err != nil || len(list) == 0 {
		b.T.Fatalf("no studies: %v", err)
	}
	for _, s := range list {
		st, err := study.Load(b.Project, s.ID)
		if err != nil {
			b.T.Fatal(err)
		}
		o, _, err := st.Validate()
		if err != nil {
			b.T.Fatalf("%s: %v", s.ID, err)
		}
		if missing := b.Manager.Missing(o.Spec()); len(missing) > 0 {
			b.T.Skipf("%s: %s", s.ID, strings.Join(missing, "; "))
		}
		rec, err := b.Manager.Submit(jobs.FromStudy(b.Project, st, jobs.Actor{Kind: "person", Via: "test"}))
		if err != nil {
			b.T.Fatalf("%s: %v", s.ID, err)
		}
		r := b.Wait(rec.ID)
		if r.Status != jobs.Succeeded {
			b.T.Errorf("%s: %s %+v", s.ID, r.Status, r.Error)
			continue
		}
		if len(st.Checks) > 0 && r.Check != checks.Pass {
			b.T.Errorf("%s: checks %+v", s.ID, r.Checks)
		}
		b.T.Logf("%s: %d checks, %s", s.ID, len(r.Checks), r.Check)
	}
}

// Missing reports whether a tool is unavailable.
func Missing(id string) bool {
	_, err := Tools().Find(id)
	var m *tools.MissingError
	return errors.As(err, &m)
}
