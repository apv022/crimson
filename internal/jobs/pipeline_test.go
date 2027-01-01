package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
)

func init() {
	// linked reads a list file and names each file on it as a further input.
	op.Register(op.Func{S: op.Spec{ID: "test.linked", Domain: "test", Title: "Linked", Params: schema.Obj(schema.R("list", schema.FilePath("List")))},
		L: func(read func(string) ([]byte, error), params map[string]any) ([]string, error) {
			b, err := read(params["list"].(string))
			if err != nil {
				return nil, err
			}
			return strings.Fields(string(b)), nil
		},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			list, err := env.Read(env.Str("list"), 1<<20)
			if err != nil {
				return nil, err
			}
			total := 0
			for _, f := range strings.Fields(string(list)) {
				b, err := env.Read(f, 1<<20)
				if err != nil {
					return nil, err
				}
				total += len(b)
			}
			r := &op.Result{}
			r.Set("bytes", op.M(float64(total), "N", ""))
			return r, nil
		}})
	op.Register(op.Func{S: op.Spec{ID: "test.load", Domain: "test", Title: "Load", Params: schema.Obj(schema.R("force", schema.Qty("Force", "N")))},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			r := &op.Result{}
			r.Set("stress", op.M(env.Float("force")*2, "Pa", ""))
			return r, nil
		}})
	op.Register(op.Func{S: op.Spec{ID: "test.sample", Domain: "test", Title: "Sample", Needs: []string{"test-sh"}, Params: schema.Obj()},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			t, err := env.Tool("test-sh")
			if err != nil {
				return nil, err
			}
			_, err = env.Exec(ctx, t, sandbox.Cmd{Args: []string{"-c", `echo '@@sample {"t":0,"v":{"a":1}}'; echo '@@sample nonsense'; echo '@@sample {"t":1,"v":{"a":2}}'; echo done`}})
			return &op.Result{}, err
		}})
}

func put(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLinkedInputs(t *testing.T) {
	m, p := newManager(t)
	put(t, p.Root, "list.txt", "models/a.stl models/b.stl")
	put(t, p.Root, "models/a.stl", "aaa")
	put(t, p.Root, "models/b.stl", "bb")
	req := Request{Project: p, Operation: "test.linked", Params: map[string]any{"list": "list.txt"}, Actor: Actor{Kind: "person"}}
	plan, err := m.Plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Inputs) != 3 {
		t.Fatalf("plan inputs %v", plan.Inputs)
	}
	r, err := m.Submit(req)
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded || r.Metrics["bytes"].Value != 5 || len(r.Inputs) != 3 {
		t.Fatalf("%s %+v %v %+v", r.Status, r.Metrics, r.Error, r.Inputs)
	}
	// A path out of the project is refused.
	put(t, p.Root, "list.txt", "../secret")
	if _, err := m.Submit(req); err == nil {
		t.Fatal("a path outside the project was accepted")
	}
}

func TestTelemetry(t *testing.T) {
	m, p := newManager(t)
	sub, _ := m.Hub.Subscribe(0)
	r, err := m.Submit(Request{Project: p, Operation: "test.sample", Params: map[string]any{}, Actor: Actor{Kind: "person"}})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded {
		t.Fatal(r.Error)
	}
	got, next, err := Telemetry(p, r.ID, 0, 0)
	if err != nil || len(got) != 2 || next != 2 {
		t.Fatalf("%d %d %v", len(got), next, err)
	}
	got, next, _ = Telemetry(p, r.ID, 1, 0)
	if len(got) != 1 || next != 2 || !strings.Contains(string(got[0]), `"a":2`) {
		t.Fatalf("%s %d", got, next)
	}
	log, _, _ := Log(p, r.ID, 0, 1<<20)
	if strings.Contains(log, "@@sample") || !strings.Contains(log, "done") {
		t.Fatalf("log %q", log)
	}
	seen := 0
	for len(sub.C) > 0 {
		if e := <-sub.C; e.Type == "telemetry" {
			seen++
		}
	}
	if seen == 0 {
		t.Fatal("no telemetry event")
	}
}

func TestPipeline(t *testing.T) {
	m, p := newManager(t)
	put(t, p.Root, "list.txt", "a")
	put(t, p.Root, "a", "1234567")
	req := Request{Project: p, Operation: "test.linked", Params: map[string]any{"list": "list.txt"}, Actor: Actor{Kind: "person"}, Title: "Chain"}

	// The metric is a force: it cannot stand in for a capacitance.
	req.Then = []study.Stage{{ID: "bad", Operation: "test.parabola", Params: map[string]any{"x": "1 nF"}, From: []study.Link{{Param: "x", Metric: "bytes"}}}}
	r, err := m.Submit(req)
	if err != nil {
		t.Fatal(err)
	}
	if r = wait(t, m, p, r.ID); r.Status != Failed {
		t.Fatalf("newtons were accepted as farads: %s %+v", r.Status, r.Metrics)
	}

	req.Then = []study.Stage{{ID: "load", Operation: "test.load", Params: map[string]any{"force": "1 N"},
		From:   []study.Link{{Param: "force", Metric: "bytes"}},
		Checks: []checks.Check{{Metric: "stress", Op: "within", Value: "14 Pa", Tolerance: "1 %"}}}}
	if r, err = m.Submit(req); err != nil {
		t.Fatal(err)
	}
	r = wait(t, m, p, r.ID)
	if r.Status != Succeeded || len(r.Children) != 2 || r.Metrics["sim.bytes"].Value != 7 || r.Metrics["load.stress"].Value != 14 || r.Check != checks.Pass {
		t.Fatalf("%s %v %+v %v %q", r.Status, r.Error, r.Metrics, r.Children, r.Check)
	}
	plan, err := m.Plan(req)
	if err != nil || plan.Runs != 2 || len(plan.Inputs) != 2 {
		t.Fatalf("%+v %v", plan, err)
	}
}
