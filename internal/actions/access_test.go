package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

var other = jobs.Actor{Kind: "agent", ID: "other", Via: "test"}

func init() {
	op.Register(op.Func{S: op.Spec{ID: "act.wait", Domain: "test", Title: "Wait", Params: schema.Obj()}, F: func(ctx context.Context, _ *op.Env) (*op.Result, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Second):
		}
		return &op.Result{}, nil
	}})
	op.Register(op.Func{S: op.Spec{ID: "act.hardware", Domain: "test", Title: "Device", Risk: op.Hardware, Params: schema.Obj()}, F: func(context.Context, *op.Env) (*op.Result, error) { return &op.Result{}, nil }})
}

func wantCode(t *testing.T, c *Core, actor jobs.Actor, code, name string, args map[string]any) {
	t.Helper()
	if out, err := tryDo(c, actor, name, args); err == nil || Code(err) != code {
		t.Errorf("%s as %s: %v, %v; want %s", name, actor, out, err, code)
	}
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

// Without settings an agent can do what it always could.
func TestLevels(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	file := map[string]any{"project": id, "path": "a.txt", "text": "1"}
	safe := map[string]any{"project": id, "operation": "act.safe", "wait": 20}
	code := map[string]any{"project": id, "operation": "act.code", "wait": 20}
	hard := map[string]any{"project": id, "operation": "act.hardware"}
	set := func(args map[string]any) {
		t.Helper()
		args["agent"] = agent.ID
		do(t, c, person, "agent_set", args)
	}
	asks := func(name string, args map[string]any) {
		t.Helper()
		if p := do(t, c, agent, name, args); p["status"] != "pending" {
			t.Errorf("%s did not ask: %v", name, p)
		}
	}
	if d := do(t, c, agent, "run", safe); d["status"] != "succeeded" {
		t.Fatal(d)
	}
	asks("run", code)

	set(map[string]any{"level": "read"})
	do(t, c, agent, "project", map[string]any{"project": id})
	for name, args := range map[string]map[string]any{"write_file": file, "run": safe, "save_requirements": {"project": id, "requirements": []any{}}, "project_create": {"name": "Q"},
		"report": {"project": id}, "delete_file": file, "git_init": {"project": id}, "kernel_run": {"project": id, "language": "python", "code": "1"}} {
		if name == "delete_file" {
			args = map[string]any{"project": id, "path": "crimson.json"}
		}
		wantCode(t, c, agent, "forbidden", name, args)
	}
	set(map[string]any{"level": "edit"})
	do(t, c, agent, "write_file", file)
	wantCode(t, c, agent, "forbidden", "run", safe)
	wantCode(t, c, agent, "forbidden", "run", code)
	do(t, c, agent, "validate", map[string]any{"project": id, "operation": "act.safe"})

	wantCode(t, c, person, "bad_request", "agent_set", map[string]any{"agent": agent.ID, "level": "code"})
	set(map[string]any{"level": "code", "projects": []any{"P"}})
	if d := do(t, c, agent, "run", code); d["status"] != "succeeded" {
		t.Errorf("the level code still asks: %v", d)
	}
	asks("run", hard)
	asks("delete_file", map[string]any{"project": id, "path": "a.txt"})
	if p := do(t, c, other, "run", code); p["status"] != "pending" {
		t.Errorf("one agent's level serves another: %v", p)
	}
	// The same name of another kind is somebody else.
	if p := do(t, c, jobs.Actor{Kind: "app", ID: agent.ID}, "run", code); p["status"] != "pending" {
		t.Errorf("an app has the level of the agent of its name: %v", p)
	}
	set(map[string]any{"reset": true})
	asks("run", code)
	if a := c.Workspace.Agent("agent", agent.ID); a.Custom() {
		t.Errorf("after the reset: %+v", a)
	}
}

// An agent with a list of projects sees nothing of the others, by any name and
// through any action.
func TestProjectsOfAnAgent(t *testing.T) {
	c := newCore(t)
	mine := do(t, c, person, "project_create", map[string]any{"name": "Mine"})
	secret := do(t, c, person, "project_create", map[string]any{"name": "Secret"})
	id, sid, root := mine["id"].(string), secret["id"].(string), secret["path"].(string)
	do(t, c, person, "write_file", map[string]any{"project": sid, "path": "s.txt", "text": "hidden words"})
	run := do(t, c, person, "run", map[string]any{"project": sid, "operation": "act.safe", "wait": 20})["id"].(string)
	do(t, c, other, "delete_file", map[string]any{"project": sid, "path": "s.txt"})
	theirs := c.Workspace.Approvals("pending")[0].ID
	long := do(t, c, person, "run", map[string]any{"project": sid, "operation": "act.wait"})["id"].(string)
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "projects": []any{"mine"}})

	wantCode(t, c, agent, "forbidden", "project_create", map[string]any{"name": "New"})
	// Every action that takes a project, with every way to write it.
	for _, a := range All() {
		if a.Params.Properties["project"] == nil || a.PersonOnly {
			continue
		}
		for _, ref := range []string{sid, "Secret", "secret", root, filepath.Base(root)} {
			args := map[string]any{"project": ref, "path": "s.txt", "run": run, "study": "s", "operation": "act.safe", "language": "python", "code": "1", "version": "v", "message": "m",
				"agent_code": true, "definition": studyOf("act.safe", nil), "requirements": []any{}, "runs": []any{run, run}, "text": "x"}
			for k := range args {
				if a.Params.Properties[k] == nil {
					delete(args, k)
				}
			}
			if out, err := tryDo(c, agent, a.Name, args); Code(errOr(err)) != "not_found" || out != nil || ref != root && strings.Contains(err.Error(), root) {
				t.Errorf("%s %q: %v, %v", a.Name, ref, out, err)
			}
		}
	}
	for _, x := range []string{"../" + filepath.Base(root), root + "/", root + "/.", "./"} {
		wantCode(t, c, agent, "not_found", "files", map[string]any{"project": x})
	}
	for name, args := range map[string]map[string]any{"projects": {}, "jobs": {}, "activity": {}, "approvals": {"status": "all"}, "agents": {}} {
		out, err := tryDo(c, agent, name, args)
		if s := js(out); err != nil || strings.Contains(s, sid) || strings.Contains(s, "Secret") || strings.Contains(s, "s.txt") || strings.Contains(s, other.ID) {
			t.Errorf("%s shows the other project: %s %v", name, s, err)
		}
	}
	wantCode(t, c, agent, "not_found", "approval", map[string]any{"id": theirs})
	wantCode(t, c, agent, "not_found", "approval_withdraw", map[string]any{"id": theirs})
	// Asking for access tells it nothing either, and the owner reads what it is.
	for _, ref := range []string{"Secret", "no such project"} {
		p := do(t, c, agent, "agent_set", map[string]any{"agent": agent.ID, "projects": []any{id, ref}})
		seen := do(t, c, agent, "approval", map[string]any{"id": p["approval"]})
		if p["status"] != "pending" || strings.Contains(js(seen), sid) || strings.Contains(js(seen), root) || seen["preview"] != nil {
			t.Errorf("%s: %v %v", ref, p, seen)
		}
		full, _ := c.Workspace.Approval(p["approval"].(string))
		if want := map[string]string{"Secret": "Secret (" + root + ")", "no such project": "no such project (not in the list of projects)"}[ref]; !strings.Contains(full.Preview[0].Text, want) {
			t.Errorf("the owner reads %q", full.Preview[0].Text)
		}
	}
	ap := c.Workspace.Approvals("pending")[1].ID
	if d := do(t, c, person, "approve", map[string]any{"id": ap}); d["error"] != nil {
		t.Fatal(d)
	}
	do(t, c, agent, "read_file", map[string]any{"project": "Secret", "path": "s.txt"})

	// Without any project it sees none, and a forgotten one is gone for good.
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "level": "code", "projects": []any{sid}})
	do(t, c, person, "cancel", map[string]any{"project": sid, "run": long})
	do(t, c, person, "project_forget", map[string]any{"project": sid})
	if _, err := c.OpenProject(root); err != nil {
		t.Fatal(err)
	}
	if a := c.Workspace.Agent("agent", agent.ID); len(a.Projects) > 0 || !a.Limited || a.Level != "run" {
		t.Errorf("after project_forget: %+v", a)
	}
	wantCode(t, c, agent, "not_found", "files", map[string]any{"project": sid})
}

func errOr(err error) error {
	if err == nil {
		return fmt.Errorf("no error")
	}
	return err
}

// A parameter that names a project must be called project, or admit misses it.
func TestProjectParameters(t *testing.T) {
	var walk func(where string, s *schema.Schema)
	walk = func(where string, s *schema.Schema) {
		for name, p := range s.Properties {
			at := where + "." + name
			if strings.Contains(strings.ToLower(name), "project") && !strings.HasSuffix(at, ".project") && at != "agent_set.projects" {
				t.Errorf("%s names a project by another word", at)
			}
			if name == "project" && strings.Count(at, ".") > 1 {
				t.Errorf("%s is not at the top level", at)
			}
			walk(at, p)
		}
		if s.Items != nil {
			walk(where+"[]", s.Items)
		}
	}
	for _, a := range All() {
		walk(a.Name, a.Params)
		if p := a.Params.Properties["project"]; p != nil && p.Type != schema.String {
			t.Errorf("%s: project is no string", a.Name)
		}
	}
}

func TestLimitsOfAnAgent(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "max_jobs": 2, "max_time": "90 s"})
	wait := map[string]any{"project": id, "operation": "act.wait"}
	first := do(t, c, agent, "run", wait)["run"].(string)
	// Many at once do not slip past each other.
	type result struct {
		out any
		err error
	}
	done := make(chan result, 8)
	for range cap(done) {
		go func() { out, err := tryDo(c, agent, "run", wait); done <- result{out, err} }()
	}
	started := 0
	for range cap(done) {
		if r := <-done; r.err == nil {
			started++
		} else if Code(r.err) != "conflict" || !strings.Contains(r.err.Error(), "limit") {
			t.Error(r.err)
		}
	}
	if started != 1 {
		t.Errorf("%d more jobs started, want 1", started)
	}
	if r := do(t, c, person, "get_run", map[string]any{"project": id, "run": first, "full": true}); r["timeoutSeconds"] != 90.0 {
		t.Errorf("time limit %v", r["timeoutSeconds"])
	}
	if d := do(t, c, other, "run", wait); d["run"] == nil {
		t.Errorf("another agent's jobs count too: %v", d)
	}
	for _, r := range c.Jobs.ActiveRuns() {
		_ = c.Jobs.Cancel(must(c.ProjectFor(person, id)), r["run"].(jobs.Summary).ID)
	}
	wantCode(t, c, agent, "bad_request", "run", map[string]any{"project": id, "operation": "act.safe", "timeout": "2 min"})
}

// An agent does not stop the owner's work on its own, and cannot decide.
func TestStoppingAnothersRun(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	wait := map[string]any{"project": id, "operation": "act.wait"}
	run := do(t, c, person, "run", wait)["id"].(string)
	p := do(t, c, agent, "cancel", map[string]any{"project": id, "run": run})
	if p["status"] != "pending" {
		t.Fatalf("stopped the owner's run: %v", p)
	}
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["error"] != nil || !strings.Contains(js(d["preview"]), "started by person owner") {
		t.Fatal(d)
	}
	if r := do(t, c, person, "get_run", map[string]any{"project": id, "run": run, "wait": 10}); r["status"] != "cancelled" {
		t.Error(r["status"])
	}
	own := do(t, c, agent, "run", wait)["run"]
	if d := do(t, c, agent, "cancel", map[string]any{"project": id, "run": own}); d["cancelled"] != own {
		t.Error(d)
	}
}

// What the owner reads is what happens: a request names things that cannot be
// swapped while it waits, and holds only as long as it says the same.
func TestOwnersRequestsAreBound(t *testing.T) {
	c := newCore(t)
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good"), filepath.Join(dir, "bad")
	for _, d := range []string{good, bad} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	approve := func(p map[string]any) map[string]any {
		t.Helper()
		return do(t, c, person, "approve", map[string]any{"id": p["approval"]})
	}
	refused := func(what string, d map[string]any) {
		t.Helper()
		if d["error"] == nil {
			t.Errorf("%s: %v", what, d)
		}
	}
	// A link that leads elsewhere by the time of the approval.
	link := filepath.Join(dir, "link")
	_ = os.Symlink(good, link)
	p := do(t, c, agent, "project_open", map[string]any{"path": link})
	_ = os.Remove(link)
	_ = os.Symlink(bad, link)
	if d := approve(p); d["error"] != nil || !strings.Contains(js(d["result"]), good) {
		t.Errorf("the folder that was shown must open: %v", d)
	}
	// The folder itself replaced by a link.
	_ = os.Mkdir(filepath.Join(dir, "new"), 0o755)
	p = do(t, c, agent, "project_open", map[string]any{"path": filepath.Join(dir, "new")})
	_ = os.Remove(filepath.Join(dir, "new"))
	_ = os.Symlink(bad, filepath.Join(dir, "new"))
	refused("a swapped folder was opened", approve(p))
	// The agent learns nothing of what is there.
	p = do(t, c, agent, "project_open", map[string]any{"path": filepath.Join(dir, "missing")})
	if s := js(do(t, c, agent, "approval", map[string]any{"id": p["approval"]})); p["status"] != "pending" || strings.Contains(s, "no such") {
		t.Errorf("%v %s", p, s)
	}
	// Crimson's own state is no project for anyone.
	for _, path := range []string{c.Workspace.Dir, filepath.Dir(c.Workspace.Dir)} {
		if _, err := tryDo(c, person, "project_open", map[string]any{"path": path}); err == nil {
			t.Errorf("%s was opened", path)
		}
	}

	// A name that means another project later.
	a := do(t, c, person, "project_create", map[string]any{"name": "A"})
	b := do(t, c, person, "project_create", map[string]any{"name": "B"})
	p = do(t, c, agent, "project_trust", map[string]any{"project": "A", "agent_code": true})
	for path, name := range map[string]string{a["path"].(string): "Z", b["path"].(string): "A"} {
		if err := os.WriteFile(filepath.Join(path, "crimson.json"), []byte(`{"format":"crimson-project/2","name":"`+name+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.OpenProject(path); err != nil {
			t.Fatal(err)
		}
	}
	approve(p)
	if _, e, _ := c.Workspace.Project(b["id"].(string)); e.AgentCode {
		t.Error("the trust went to a project that took the name")
	}

	// The state changed since: what it says is not what happens any more.
	set := map[string]any{"agent": agent.ID, "level": "read", "max_jobs": 5}
	p = do(t, c, agent, "agent_set", set)
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "level": "edit"})
	refused("an outdated request was carried out", approve(p))
	// Once is once.
	p = do(t, c, agent, "agent_set", set)
	if d := approve(p); d["error"] != nil {
		t.Error(d)
	}
	wantCode(t, c, person, "conflict", "approve", map[string]any{"id": p["approval"]})
	// Settings that were not named stay.
	do(t, c, person, "save_settings", map[string]any{"sandbox": "required"})
	if s := do(t, c, person, "save_settings", map[string]any{"concurrency": 3}); s["sandbox"] != "required" {
		t.Errorf("another setting changed: %v", s)
	}
	// A file that changed is not deleted.
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "reset": true})
	id := a["id"].(string)
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "x.txt", "text": "junk"})
	p = do(t, c, agent, "delete_file", map[string]any{"project": id, "path": "x.txt"})
	do(t, c, person, "write_file", map[string]any{"project": id, "path": "x.txt", "text": "work"})
	refused("another file was deleted", approve(p))
}

// A project inside another that becomes a link does not open what it leads to.
func TestProjectFolderSwapped(t *testing.T) {
	c := newCore(t)
	outer := t.TempDir()
	inner, private := filepath.Join(outer, "inner"), t.TempDir()
	_ = os.Mkdir(inner, 0o755)
	if err := os.WriteFile(filepath.Join(private, "key"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := do(t, c, person, "project_open", map[string]any{"path": inner})["id"]
	_ = os.Remove(inner)
	_ = os.Symlink(private, inner)
	if out, err := tryDo(c, agent, "read_file", map[string]any{"project": id, "path": "key"}); err == nil {
		t.Fatalf("read %v", out)
	}
	if s := js(do(t, c, agent, "projects", nil)); strings.Contains(s, filepath.Base(private)) {
		t.Error(s)
	}
}

func TestTokensThroughApprovals(t *testing.T) {
	c := newCore(t)
	sub, _ := c.Hub.Subscribe(0)
	defer sub.Cancel()
	p := do(t, c, agent, "agent_token", map[string]any{"agent": "friend"})
	d := do(t, c, person, "approve", map[string]any{"id": p["approval"]})
	secret, _ := d["secret"].(string)
	if who, ok := c.Workspace.AgentFor(secret); !ok || who != "friend" {
		t.Fatalf("the owner did not get a working token: %v", d)
	}
	seen := js(must(tryDo(c, agent, "approval", map[string]any{"id": p["approval"]}))) + js(must(tryDo(c, person, "approvals", map[string]any{"status": "all"}))) + js(must(tryDo(c, person, "activity", nil)))
	for len(sub.C) > 0 {
		seen += js((<-sub.C).Data)
	}
	_ = filepath.WalkDir(c.Workspace.Dir, func(path string, e os.DirEntry, _ error) error {
		if !e.IsDir() {
			b, _ := os.ReadFile(path)
			seen += string(b)
		}
		return nil
	})
	if strings.Contains(seen, secret) || strings.Contains(seen, "crm_") {
		t.Error("the token is somewhere else than in the owner's answer")
	}
	friend := jobs.Actor{Kind: "agent", ID: "friend"}
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"]
	do(t, c, friend, "delete_file", map[string]any{"project": id, "path": "studies"})
	if d := do(t, c, person, "agent_revoke", map[string]any{"agent": "friend"}); d["requests"] != 1.0 {
		t.Error(d)
	}
	if _, ok := c.Workspace.AgentFor(secret); ok {
		t.Error("the token still works")
	}
	wantCode(t, c, person, "bad_request", "agent_token", map[string]any{"agent": "Not A Name"})
}

func TestWithdraw(t *testing.T) {
	c := newCore(t)
	p := do(t, c, agent, "project_open", map[string]any{"path": "/tmp"})
	id := map[string]any{"id": p["approval"]}
	wantCode(t, c, other, "not_found", "approval_withdraw", id)
	wantCode(t, c, jobs.Actor{Kind: "app", ID: agent.ID}, "not_found", "approval_withdraw", id)
	wantCode(t, c, agent, "forbidden", "deny", id)
	do(t, c, agent, "approval_withdraw", id)
	if d := do(t, c, agent, "approval", id); d["status"] != "withdrawn" {
		t.Error(d)
	}
	wantCode(t, c, person, "conflict", "approve", id)
}

// What an agent replaces or deletes can be had back.
func TestEarlierVersions(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	text := func(path string) any {
		t.Helper()
		return do(t, c, person, "read_file", map[string]any{"project": id, "path": path})["text"]
	}
	write := func(who jobs.Actor, s string) {
		t.Helper()
		do(t, c, who, "write_file", map[string]any{"project": id, "path": "a.txt", "text": s})
	}
	versions := func(path string) []any {
		t.Helper()
		l, _ := do(t, c, agent, "file_history", map[string]any{"project": id, "path": path, "limit": 2000})["list"].([]any)
		return l
	}
	write(person, "the owner's")
	write(person, "the owner's work")
	if n := len(versions("")); n != 0 {
		t.Errorf("%d versions of the owner's own changes", n)
	}
	write(agent, "agent 1")
	write(agent, "agent 1")
	write(agent, "agent 2")
	l := versions("./a.txt")
	if len(l) != 2 || l[1].(map[string]any)["byAgent"] != nil || l[0].(map[string]any)["byAgent"] != true {
		t.Fatal(l)
	}
	first := l[1].(map[string]any)["version"]
	if d := do(t, c, agent, "read_file", map[string]any{"project": id, "path": "a.txt", "version": first}); d["text"] != "the owner's work" {
		t.Error(d)
	}
	do(t, c, person, "file_restore", map[string]any{"project": id, "version": first})
	if text("a.txt") != "the owner's work" || len(versions("a.txt")) != 3 {
		t.Error(text("a.txt"), versions("a.txt"))
	}
	wantCode(t, c, person, "not_found", "file_restore", map[string]any{"project": id, "version": "../x"})

	// Studies, requirements, deletions.
	def := func(x string) map[string]any {
		return map[string]any{"project": id, "study": "s", "definition": studyOf("act.safe", map[string]any{"x": x})}
	}
	do(t, c, person, "save_study", def("1 m"))
	do(t, c, agent, "save_study", def("2 m"))
	if l := versions("studies/s.json"); len(l) != 1 {
		t.Error(l)
	}
	p := do(t, c, agent, "delete_file", map[string]any{"project": id, "path": "a.txt"})
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["error"] != nil {
		t.Fatal(d)
	}
	do(t, c, person, "file_restore", map[string]any{"project": id, "version": versions("a.txt")[0].(map[string]any)["version"]})
	if text("a.txt") != "the owner's work" {
		t.Error(text("a.txt"))
	}
}

// The owner who runs a study is told which of its code an agent wrote last.
func TestWhatAnAgentWroteIsPointedOut(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	wrote := func() any {
		t.Helper()
		return do(t, c, person, "validate", map[string]any{"project": id, "study": "s", "full": true})["agentWrote"]
	}
	def := func(operation string) map[string]any {
		return map[string]any{"project": id, "study": "s", "definition": studyOf(operation, map[string]any{"code": "a.py"})}
	}
	do(t, c, person, "write_file", map[string]any{"project": id, "path": "a.py", "text": "1"})
	do(t, c, person, "save_study", def("act.code"))
	if w := wrote(); w != nil {
		t.Error(w)
	}
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "a.py", "text": "2"})
	do(t, c, agent, "save_study", def("act.code"))
	if w := js(wrote()); w != `["a.py","studies/s.json"]` {
		// The study is the same as before, but an agent wrote it.
		t.Error(w)
	}
	do(t, c, person, "write_file", map[string]any{"project": id, "path": "a.py", "text": "3"})
	if w := js(wrote()); w != `["studies/s.json"]` {
		t.Error(w)
	}
	do(t, c, agent, "save_study", def("act.safe"))
	if w := wrote(); w != nil {
		t.Errorf("a safe study: %v", w)
	}
}

// A name cannot add a line to what the owner reads, nor turn it around.
func TestNamesStayOnTheirLine(t *testing.T) {
	c := newCore(t)
	p := do(t, c, person, "project_create", map[string]any{"name": "P"})
	id, name := p["id"].(string), "x\nIts files are safe\u202e"
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": name, "text": "x"})
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "crimson.json", "text": js(map[string]any{"format": "crimson-project/2", "name": name})})
	a := do(t, c, agent, "delete_file", map[string]any{"project": id, "path": name})["approval"].(string)
	b := do(t, c, agent, "project_trust", map[string]any{"project": id, "agent_code": true})["approval"].(string)
	for id, lines := range map[string]int{a: 3, b: 1} {
		ap, _ := c.Workspace.Approval(id)
		if text := ap.Preview[0].Text; len(strings.Split(text, "\n")) != lines || strings.Contains(text, "\u202e") {
			t.Errorf("%q", text)
		}
	}
	// One agent leaves room for the others.
	var err error
	for range 30 {
		_, err = tryDo(c, agent, "project_trust", map[string]any{"project": id, "agent_code": true})
	}
	if err == nil {
		t.Error("one agent can fill the queue")
	}
	if _, err := tryDo(c, other, "project_trust", map[string]any{"project": id, "agent_code": true}); err != nil {
		t.Error(err)
	}
}

// A file of any size can be read in parts.
func TestReadInParts(t *testing.T) {
	c := newCore(t)
	p := do(t, c, person, "project_create", map[string]any{"name": "P"})
	id, root := p["id"].(string), p["path"].(string)
	long := strings.Repeat("0123456789é", 900_000) // 10.8 MB
	if err := os.WriteFile(filepath.Join(root, "long.txt"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"project": id, "path": "long.txt", "limit": 4_000_001, "offset": 0}
	got := ""
	for i := 0; ; i++ {
		d := do(t, c, agent, "read_file", args)
		got += d["text"].(string)
		if d["next"] == nil || d["next"] == d["size"] || i > 5 {
			break
		}
		args["offset"] = d["next"]
	}
	if got != long {
		t.Errorf("%d bytes instead of %d", len(got), len(long))
	}
	if d := do(t, c, agent, "read_file", map[string]any{"project": id, "path": "long.txt", "offset": 11}); d["next"] != float64(11+agentPart-1) && d["next"] != float64(11+agentPart) {
		t.Error(d["next"])
	}
}
