package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/study"
)

// An imported project can hold run folders with links in them.
func TestImportedRunsCannotLinkOut(t *testing.T) {
	_, p := newManager(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "0.json"), []byte(`{"type":"text","title":"t","text":"hunter2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(p.Root, "runs", "r1")
	if err := os.MkdirAll(run, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, "run.json"), []byte(`{"format":"crimson-run/3","id":"r1","status":"succeeded"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"output.log": filepath.Join(secret, "0.json"), "views": secret} {
		if err := os.Symlink(target, filepath.Join(run, name)); err != nil {
			t.Fatal(err)
		}
	}
	if text, _, err := Log(p, "r1", 0, 0); err == nil || strings.Contains(text, "hunter2") {
		t.Errorf("the log followed a link: %q %v", text, err)
	}
	if v, err := LoadView(p, "r1", 0, 0); err == nil {
		t.Errorf("a view followed a link: %+v", v)
	}
}

// An approval also covers the files that a sweep goes over, and every run of
// the sweep gets the reviewed contents.
func TestApprovalCoversSweptFiles(t *testing.T) {
	m, p := newManager(t)
	write := func(name, text string) {
		if err := p.WriteBytes(name, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "a")
	write("b.txt", "b")
	req := Request{Project: p, Operation: "test.area", Params: map[string]any{"n": 4.0, "notes": "a.txt"}, Actor: person,
		Sweep: &study.Sweep{Param: "notes", Values: []any{"a.txt", "b.txt"}}}
	plan, err := m.Plan(req)
	if err != nil || len(plan.Inputs) != 2 {
		t.Fatalf("reviewed inputs %v %v", plan, err)
	}
	req.ExpectInputs = plan.Inputs
	r, err := m.Submit(req)
	if err != nil {
		t.Fatal(err)
	}
	if r = wait(t, m, p, r.ID); r.Status != Succeeded {
		t.Fatalf("unchanged files should run: %+v", r.Error)
	}
	write("b.txt", "changed")
	if r, err = m.Submit(req); err != nil {
		t.Fatal(err)
	}
	if r = wait(t, m, p, r.ID); r.Status == Succeeded {
		t.Fatal("a swept file changed after the review and ran")
	}
}
