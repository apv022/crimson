package actions

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
)

var person = jobs.Actor{Kind: "person", ID: "owner", Via: "test"}
var agent = jobs.Actor{Kind: "agent", ID: "raygent", Via: "test"}

func init() {
	spec := func(id string, risk op.Risk) op.Spec {
		return op.Spec{ID: id, Domain: "test", Title: id, Risk: risk, Params: schema.Obj(
			schema.F("x", schema.Qty("x", "m").With("2 m")),
			schema.F("code", schema.FilePath("Script")),
		)}
	}
	run := func(ctx context.Context, env *op.Env) (*op.Result, error) {
		r := &op.Result{}
		r.Set("square", op.M(env.Float("x")*env.Float("x"), "m^2", ""))
		r.Add(op.PlotView("Line", "t", "s", "x", "m", op.Line("x", []float64{0, 1}, []float64{0, env.Float("x")})))
		return r, nil
	}
	op.Register(op.Func{S: spec("act.safe", op.Safe), F: run})
	op.Register(op.Func{S: spec("act.code", op.Code), F: run})
	op.Register(op.Func{S: op.Spec{ID: "act.linked", Domain: "test", Title: "Linked", Risk: op.Code, Params: schema.Obj(schema.R("list", schema.FilePath("List")))}, F: run,
		L: func(read func(string) ([]byte, error), params map[string]any) ([]string, error) {
			b, err := read(params["list"].(string))
			return strings.Fields(string(b)), err
		}})
}

func newCore(t *testing.T) *Core {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	c := New(w, "test")
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// do runs an action and returns its result as generic JSON.
func do(t *testing.T, c *Core, actor jobs.Actor, name string, args any) map[string]any {
	t.Helper()
	out, err := tryDo(c, actor, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(out)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		var list []any
		if json.Unmarshal(b, &list) != nil {
			t.Fatalf("%s: %s", name, b)
		}
		return map[string]any{"list": list}
	}
	return m
}

func tryDo(c *Core, actor jobs.Actor, name string, args any) (any, error) {
	b, _ := json.Marshal(args)
	return c.Dispatch(context.Background(), actor, name, b)
}

func TestWorkflow(t *testing.T) {
	c := newCore(t)
	pr := do(t, c, agent, "project_create", map[string]any{"name": "Beam test"})
	id := pr["id"].(string)
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "data/a.csv", "text": "x\n1\n"})
	do(t, c, agent, "save_study", map[string]any{"project": id, "study": "sq", "definition": map[string]any{
		"format": "crimson-study/1", "title": "Square", "operation": "act.safe", "params": map[string]any{"x": "300 mm"},
		"checks": []any{map[string]any{"metric": "square", "op": "within", "value": "0.09 m^2", "tolerance": "1 %"}}}})
	do(t, c, agent, "save_requirements", map[string]any{"project": id, "requirements": []any{
		map[string]any{"study": "sq", "metric": "square", "op": "<=", "value": "0.1 m^2", "text": "Area stays small"}}})

	plan := do(t, c, agent, "validate", map[string]any{"project": id, "study": "sq"})
	if plan["runs"].(float64) != 1 {
		t.Fatalf("plan %v", plan)
	}
	r1 := do(t, c, agent, "run", map[string]any{"project": id, "study": "sq", "wait": 30})
	if r1["status"] != "succeeded" || r1["check"] != "pass" {
		t.Fatalf("run %v", r1)
	}
	whole := do(t, c, agent, "get_run", map[string]any{"project": id, "run": r1["run"], "full": true})
	if got := whole["metrics"].(map[string]any)["square"].(map[string]any)["value"].(float64); got < 0.0899 || got > 0.0901 {
		t.Fatalf("square = %v", got)
	}
	r2 := do(t, c, agent, "run", map[string]any{"project": id, "study": "sq", "params": map[string]any{"x": "0.4 m"}, "wait": 30})
	if r2["check"] != "fail" {
		t.Fatalf("expected a failed check: %v", r2["checks"])
	}
	// An agent's tool cuts long answers: it gets lines unless it asks for all.
	short := do(t, c, agent, "get_run", map[string]any{"project": id, "run": r1["run"]})
	if b, _ := json.Marshal(short); len(b) > 1500 || short["status"] != "succeeded" || !strings.Contains(string(b), "check pass") {
		t.Fatalf("brief %s", b)
	}
	if full := do(t, c, agent, "get_run", map[string]any{"project": id, "run": r1["run"], "full": true}); full["metrics"] == nil {
		t.Fatal(full)
	}
	st := do(t, c, agent, "requirements", map[string]any{"project": id})["list"].([]any)[0].(map[string]any)
	if st["status"] != "fail" {
		t.Fatalf("requirement %v", st)
	}
	cmp := do(t, c, agent, "compare", map[string]any{"project": id, "runs": []any{r1["run"], r2["run"]}, "full": true})
	if len(cmp["views"].([]any)) != 2 {
		t.Fatalf("compare %v", cmp)
	}
	// 0.3 m and 0.4 m squared: the change is 0.07 m^2, or 7/9 of the first.
	table := cmp["views"].([]any)[0].(map[string]any)["table"].(map[string]any)
	row := table["rows"].([]any)[0].([]any)
	if d, r := row[4].(float64), row[5].(float64); row[0] != "square" || row[1] != "m^2" || math.Abs(d-0.07) > 1e-12 || math.Abs(r-700.0/9) > 1e-9 {
		t.Fatalf("differences %v", row)
	}
	exp := do(t, c, agent, "export", map[string]any{"project": id, "run": r1["run"]})
	text := do(t, c, agent, "read_file", map[string]any{"project": id, "path": exp["path"]})["text"].(string)
	if !strings.Contains(text, "t [s]") {
		t.Fatalf("csv %q", text)
	}
	do(t, c, agent, "export", map[string]any{"project": id, "run": r1["run"], "format": "zip"})
	rep := do(t, c, agent, "report", map[string]any{"project": id, "title": "Area check", "notes": "A <b>note</b>"})
	page := do(t, c, agent, "read_file", map[string]any{"project": id, "path": rep["html"]})["text"].(string)
	if !strings.Contains(page, "<svg") || strings.Contains(page, "<b>note") || !strings.Contains(page, "Area stays small") {
		t.Fatalf("report %s", page[:min(len(page), 3000)])
	}
	over := do(t, c, agent, "project", map[string]any{"project": "Beam test"})
	if len(over["runs"].([]any)) != 2 {
		t.Fatalf("overview %v", over)
	}
}

// A page and an agent may edit the same file; the one that read an older
// version is refused instead of undoing the other's work.
func TestWriteFileOnlyIfUnchanged(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "Two writers"})["id"].(string)
	do(t, c, person, "write_file", map[string]any{"project": id, "path": "a.json", "text": "1"})
	was := do(t, c, person, "read_file", map[string]any{"project": id, "path": "a.json"})["sha256"]
	now := do(t, c, agent, "write_file", map[string]any{"project": id, "path": "a.json", "text": "2", "if_sha256": was})["sha256"]
	_, err := tryDo(c, person, "write_file", map[string]any{"project": id, "path": "a.json", "text": "3", "if_sha256": was})
	var e *Error
	if !errors.As(err, &e) || e.Code != "conflict" {
		t.Fatalf("an old version was accepted: %v", err)
	}
	f := do(t, c, person, "read_file", map[string]any{"project": id, "path": "a.json"})
	if f["text"] != "2" || f["sha256"] != now {
		t.Fatalf("file %v", f)
	}
	if _, err := tryDo(c, person, "write_file", map[string]any{"project": id, "path": "new.json", "text": "3", "if_sha256": was}); err == nil {
		t.Fatal("a file that does not exist cannot be unchanged")
	}
}

func TestApprovals(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "scripts/a.py", "text": "print(1)\n"})
	args := map[string]any{"project": id, "operation": "act.code", "params": map[string]any{"code": "scripts/a.py"}}

	// Agents cannot run code on their own.
	p := do(t, c, agent, "run", args)
	if p["status"] != "pending" || p["approval"] == nil {
		t.Fatalf("expected an approval request: %v", p)
	}
	ap := p["approval"].(string)
	got := do(t, c, agent, "approval", map[string]any{"id": ap})
	if prev := got["preview"].([]any); len(prev) != 1 || !strings.Contains(prev[0].(map[string]any)["text"].(string), "print(1)") {
		t.Fatalf("preview %v", got)
	}
	for _, name := range []string{"approve", "deny", "project_trust", "project_open", "project_forget"} {
		if _, err := tryDo(c, agent, name, map[string]any{"id": ap, "project": id, "path": "/", "agent_code": true}); Code(err) != "forbidden" {
			t.Fatalf("%s for an agent: %v", name, err)
		}
	}
	// A call that cannot run is refused at once, without bothering the owner.
	bad := map[string]any{"project": id, "operation": "act.code", "params": map[string]any{"script": "scripts/a.py"}}
	if _, err := tryDo(c, agent, "run", bad); err == nil || !strings.Contains(err.Error(), "unknown parameter") {
		t.Fatalf("invalid call: %v", err)
	}
	// Agents cannot read or change settings.
	if _, err := tryDo(c, agent, "save_settings", map[string]any{"remote_terminal": true}); Code(err) != "forbidden" {
		t.Fatalf("settings: %v", err)
	}
	if s := do(t, c, person, "save_settings", map[string]any{"remote_terminal": true}); s["remoteTerminal"] != true {
		t.Fatal(s)
	}
	// A changed file voids the approval.
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "scripts/a.py", "text": "print(2)\n"})
	d := do(t, c, person, "approve", map[string]any{"id": ap})
	if d["status"] != "approved" || d["error"] == nil || d["run"] != nil {
		t.Fatalf("a changed input must stop the run: %v", d)
	}
	// Unchanged, it runs as the agent.
	ap = do(t, c, agent, "run", args)["approval"].(string)
	d = do(t, c, person, "approve", map[string]any{"id": ap})
	if d["run"] == nil || d["error"] != nil {
		t.Fatalf("approve %v", d)
	}
	r := do(t, c, person, "get_run", map[string]any{"project": id, "run": d["run"], "wait": 30})
	if r["status"] != "succeeded" || r["actor"].(map[string]any)["id"] != "raygent" {
		t.Fatalf("run %v", r)
	}
	if _, err := tryDo(c, person, "approve", map[string]any{"id": ap}); err == nil {
		t.Fatal("an approval is used once")
	}
	// Destructive actions wait too, even in trusted projects.
	do(t, c, person, "project_trust", map[string]any{"project": id, "agent_code": true})
	if out := do(t, c, agent, "run", args); out["status"] == "pending" {
		t.Fatalf("trusted project should run code: %v", out)
	}
	p = do(t, c, agent, "delete_run", map[string]any{"project": id, "run": d["run"]})
	if p["status"] != "pending" {
		t.Fatalf("delete %v", p)
	}
	p = do(t, c, agent, "delete_file", map[string]any{"project": id, "path": "scripts/a.py"})
	if p["status"] != "pending" {
		t.Fatalf("delete %v", p)
	}
	do(t, c, person, "deny", map[string]any{"id": p["approval"]})
	if _, err := os.Stat(filepath.Join(c.Workspace.ProjectHome, "P", "scripts", "a.py")); err != nil {
		t.Fatal(err)
	}
}

func TestAgentLimits(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	for name, args := range map[string]map[string]any{
		"write_file":     {"project": id, "path": "../x", "text": "1"},
		"write_file ":    {"project": id, "path": ".git/config", "text": "[core]\n"},
		"write_file  ":   {"project": id, "path": "runs/x/run.json", "text": "{}"},
		"project_create": {"name": "Q", "path": "/tmp/somewhere-else"},
		"read_file":      {"project": id, "path": "/etc/passwd"},
		"run":            {"project": id, "operation": "act.safe", "params": map[string]any{"nope": 1}},
		"capability":     {"operation": "nothing.here"},
		"project":        {"project": "/etc"},
	} {
		if _, err := tryDo(c, agent, strings.TrimSpace(name), args); err == nil {
			t.Errorf("%s %v should fail", name, args)
		}
	}
	if acts := do(t, c, person, "activity", map[string]any{})["list"].([]any); len(acts) == 0 {
		t.Error("no activity recorded")
	}
}

func TestGitAndMigrate(t *testing.T) {
	c := newCore(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n name = Tester\n email = t@example.invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := do(t, c, person, "project_open", map[string]any{"path": old})["id"].(string)
	m := do(t, c, person, "migrate", map[string]any{"project": id, "dry_run": true})
	if _, err := os.Stat(filepath.Join(old, "crimson.json")); err == nil {
		t.Fatal("dry run wrote files")
	}
	if len(m["added"].([]any)) != 1 {
		t.Fatalf("migrate %v", m)
	}
	do(t, c, person, "migrate", map[string]any{"project": id})
	if _, err := os.Stat(filepath.Join(old, "crimson.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := tryDo(c, person, "git_status", map[string]any{"project": id}); err == nil {
		t.Fatal("no repository yet")
	}
	do(t, c, person, "git_init", map[string]any{"project": id})
	// A hook in the repository must not run.
	hook := filepath.Join(old, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+filepath.Join(old, "hooked")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := do(t, c, person, "git_status", map[string]any{"project": id})
	if len(st["files"].([]any)) < 2 {
		t.Fatalf("status %v", st)
	}
	do(t, c, agent, "git_commit", map[string]any{"project": id, "message": "start"})
	if _, err := os.Stat(filepath.Join(old, "hooked")); err == nil {
		t.Fatal("the hook ran")
	}
	log := do(t, c, person, "git_log", map[string]any{"project": id})["list"].([]any)
	if len(log) != 1 || log[0].(map[string]any)["author"] != "Tester" {
		t.Fatalf("log %v", log)
	}
	if err := os.WriteFile(filepath.Join(old, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d := do(t, c, person, "git_diff", map[string]any{"project": id})["diff"].(string); !strings.Contains(d, "+changed") {
		t.Fatalf("diff %q", d)
	}
}

func TestCapabilityForm(t *testing.T) {
	c := newCore(t)
	if got := do(t, c, agent, "capability", map[string]any{"operation": "act.safe"}); got["form"] != nil {
		t.Fatal("the form description is only sent when asked for")
	}
	form := do(t, c, person, "capability", map[string]any{"operation": "act.safe", "form": true})["form"].(map[string]any)
	x := form["properties"].(map[string]any)["x"].(map[string]any)
	if x["unit"] != "m" || x["type"] != "quantity" || form["order"].([]any)[0] != "x" {
		t.Fatalf("form %v", form)
	}
}

func TestEveryActionHasSchema(t *testing.T) {
	for _, a := range All() {
		if a.Summary == "" {
			t.Errorf("%s has no summary", a.Name)
		}
		if _, err := json.Marshal(a.Params.JSONSchema()); err != nil {
			t.Errorf("%s: %v", a.Name, err)
		}
	}
}
