package solapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestManifestIsAccepted(t *testing.T) {
	b, err := ManifestJSON("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	m, err := sol.ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"crimson.run", "crimson.capabilities", "crimson.get_run", "crimson.write_file"} {
		if _, ok := m.Action(name); !ok {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"crimson.approve", "crimson.deny"} {
		if _, ok := m.Action(name); ok {
			t.Errorf("%s must not be offered", name)
		}
	}
	for name, effect := range map[string]string{"project_trust": sol.EffectWrite, "project_open": sol.EffectWrite, "agent_set": sol.EffectWrite, "agent_revoke": sol.EffectDestructive} {
		if a, ok := m.Action("crimson." + name); !ok || a.Effect != effect || a.Approval != sol.ApprovalNever || !strings.Contains(a.Description, "The owner is always asked first, in Crimson.") {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if a, _ := m.Action("crimson.delete_file"); a.Approval != sol.ApprovalAgents || a.Effect != sol.EffectDestructive {
		t.Errorf("delete_file %+v", a)
	}
	// Sol's validator accepts a quantity given as a string.
	a, _ := m.Action("crimson.run")
	if err := a.Input.Validate(json.RawMessage(`{"project":"p","operation":"x","params":{"l":"2 m"},"timeout":"1 min"}`)); err != nil {
		t.Error(err)
	}
}

func TestActionCallers(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	core := actions.New(w, "test")
	defer core.Close(context.Background())
	srv := httptest.NewServer(Actions(core))
	defer srv.Close()
	call := func(name, body string, h map[string]string) (int, string) {
		r, _ := http.NewRequest("POST", srv.URL+"/_sol/actions/crimson."+name, strings.NewReader(body))
		for k, v := range h {
			r.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v any
		_ = json.NewDecoder(res.Body).Decode(&v)
		b, _ := json.Marshal(v)
		return res.StatusCode, string(b)
	}
	self := map[string]string{"Sol-Person": "p", "Sol-Device": "d", "Sol-Self": "1"}
	agent := map[string]string{"Sol-Person": "p", "Sol-Device": "d", "Sol-Self": "1", "Sol-Agent": "a1"}
	if code, body := call("projects", "{}", map[string]string{"Sol-Person": "someone"}); code != 403 {
		t.Fatal("a contact must be refused", code, body)
	}
	code, body := call("project_create", `{"name":"S"}`, agent)
	if code != 200 || !strings.Contains(body, `"id"`) {
		t.Fatal(code, body)
	}
	if code, body = call("write_file", `{"project":"S","path":"a.txt","text":"x"}`, agent); code != 200 {
		t.Fatal(code, body)
	}
	// Unapproved destructive calls wait in Crimson's queue.
	if code, body = call("delete_file", `{"project":"S","path":"a.txt"}`, agent); code != 200 || !strings.Contains(body, `"pending"`) {
		t.Fatal(code, body)
	}
	// Once approved in Sol's inbox the daemon sends the request time.
	approved := map[string]string{"Sol-Person": "p", "Sol-Self": "1", "Sol-Agent": "a1", "Sol-Requested": "2026-01-01T00:00:00Z"}
	if code, body = call("delete_file", `{"project":"S","path":"a.txt"}`, approved); code != 200 || !strings.Contains(body, `"deleted"`) {
		t.Fatal(code, body)
	}
	// Sol cannot show what code a call would run, so Crimson asks itself.
	if code, body = call("kernel_run", `{"project":"S","language":"python","code":"1"}`, approved); code != 200 || !strings.Contains(body, `"pending"`) {
		t.Fatal(code, body)
	}
	// What the owner decides is asked in Crimson, whatever Sol's inbox said and
	// also of the owner, whose shell may be an agent's.
	app := map[string]string{"Sol-Person": "p", "Sol-Self": "1", "Sol-App": "notes", "Sol-Requested": "2026-01-01T00:00:00Z"}
	for who, h := range map[string]map[string]string{"agent": agent, "approved": approved, "app": app, "owner": self} {
		for name, args := range map[string]string{"project_trust": `{"project":"S","agent_code":true}`, "agent_set": `{"agent":"a1","level":"code","projects":["S"]}`, "agent_revoke": `{"agent":"x"}`} {
			if code, body = call(name, args, h); code != 200 || !strings.Contains(body, `"pending"`) {
				t.Errorf("%s by %s: %d %s", name, who, code, body)
			}
		}
	}
	if code, body = call("approve", `{"id":"x"}`, self); code != 404 {
		t.Error("approve over sol do:", code, body)
	}
	person := jobs.Actor{Kind: "person", ID: "owner", Via: "sol"}
	for _, a := range w.Approvals("pending") {
		if a.Action == "agent_set" && a.Kind == "person" {
			if d, err := core.Decide(context.Background(), person, a.ID, true); err != nil || d.Error != "" {
				t.Error(d, err)
			}
			break
		}
	}
	// The level holds for the agent that Sol verified, not for an app of its name.
	if code, body = call("run", `{"project":"S","operation":"none.such"}`, agent); code != 404 {
		t.Error(code, body)
	}
	if got := w.Agent("agent", "a1"); got.Level != "code" {
		t.Error(got)
	}
	if got := w.Agent("app", "a1"); got.Level != "run" {
		t.Error(got)
	}
	if code, body = call("agents", `{}`, agent); code != 200 || !strings.Contains(body, `"level":"code"`) || strings.Contains(body, "notes") {
		t.Error(code, body)
	}
	dry := map[string]string{"Sol-Self": "1", "Sol-Dry-Run": "1"}
	if code, body = call("write_file", `{"project":"S","path":"b.txt","text":"x"}`, dry); code != 200 || !strings.Contains(body, "would") {
		t.Fatal(code, body)
	}
	if code, body = call("read_file", `{"project":"S","path":"b.txt"}`, self); code != 404 {
		t.Fatal("dry run wrote", code, body)
	}
}

// Nothing that Crimson's schemas say is lost on the way to Sol: it is in Sol's
// schema, or in the action's description, which Sol shows.
func TestSolSchemaKeepsWhatItCan(t *testing.T) {
	described := ""
	var same func(where string, in *schema.Schema, out *sol.Schema)
	same = func(where string, in *schema.Schema, out *sol.Schema) {
		if out == nil {
			t.Errorf("%s: missing", where)
			return
		}
		want := in.Type
		if in.Type == schema.Quantity || in.Type == schema.Any {
			want = ""
		}
		if out.Type != want {
			t.Errorf("%s: type %q, want %q", where, out.Type, want)
		}
		if in.See != "" {
			return
		}
		// A choice below the top level is in the description (see reduce).
		at := strings.Count(where, ".") + strings.Count(where, "[]")
		if at < 2 && len(out.Enum) != len(in.Enum) {
			t.Errorf("%s: choices are lost", where)
		}
		if at >= 2 && len(in.Enum) > 1 && (out.Enum != nil || !strings.Contains(described, strings.Join(in.Enum, "|"))) {
			t.Errorf("%s: %v is not in the description", where, in.Enum)
		}
		if len(out.Properties) != len(in.Properties) || (out.Items == nil) != (in.Items == nil) {
			t.Errorf("%s: properties or items are lost", where)
		}
		if !in.Opt && strings.Join(out.Required, " ") != strings.Join(in.Required, " ") {
			t.Errorf("%s: required %v, want %v", where, out.Required, in.Required)
		}
		for k, p := range in.Properties {
			same(where+"."+k, p, out.Properties[k])
		}
		if in.Items != nil {
			same(where+"[]", in.Items, out.Items)
		}
	}
	m := Manifest("1")
	for _, s := range m.Actions {
		a, ok := actions.Get(strings.TrimPrefix(s.Name, ID+"."))
		if !ok || a.PersonOnly || a.Hidden {
			t.Errorf("%s must not be offered", s.Name)
			continue
		}
		described = s.Description
		same(a.Name, a.Params, s.Input)
		if a.Returns == "" || !strings.Contains(s.Description, "Returns "+a.Returns) {
			t.Errorf("%s does not say what it returns", a.Name)
		}
		// Raygent shows 600 characters of one action and 140 in a list.
		if n := len([]rune(s.Description)); n > 600 {
			t.Errorf("%s: the description has %d characters", a.Name, n)
		}
	}
	for _, a := range actions.All() {
		if _, ok := m.Action(ID + "." + a.Name); ok == (a.PersonOnly || a.Hidden) {
			t.Errorf("%s: offered %v, owner only %v", a.Name, ok, a.PersonOnly)
		}
	}
	run, _ := m.Action("crimson.run")
	for _, want := range []string{"sweep: {param*, values, from, to, steps, log}", "goal* min|max|target", "op* <=|>=|<|>|==|within|between", "timeout: a number in s or text with a unit", "crimson.actions with name run"} {
		if !strings.Contains(run.Description, want) {
			t.Errorf("no %q in %s", want, run.Description)
		}
	}
	// What Sol checks before Crimson does.
	for args, good := range map[string]bool{
		`{"project":"p","operation":"x","timeout":30,"sweep":{"param":"a","values":["1 m",2],"from":"1 mm"}}`: true,
		`{"project":"p","operation":"x","sweep":{},"optimize":{},"convergence":{}}`:                           true,
		`{"project":"p","checks":[{"metric":"m","op":"between","value":[1,"2 m"]}]}`:                          true,
		`{"project":"p","checks":[{"metric":"m","op":"=<","value":1}]}`:                                       true, // Crimson names the choices
		`{"project":"p","checks":[{"metric":"m","op":"<"}]}`:                                                  false,
		`{"operation":"x"}`: false,
	} {
		if err := run.Input.Validate(json.RawMessage(args)); (err == nil) != good {
			t.Errorf("%s: %v", args, err)
		}
	}
}

// sol do in a shell is an agent more often than not, and Sol does not always
// know: the answer is short for everybody who does not ask for all of it.
func TestShortAnswersThroughSol(t *testing.T) {
	a, _ := actions.Get("get_run")
	for body, want := range map[string]string{`{"run":"r"}`: `{"full":false,"run":"r"}`, ``: `{"full":false}`, `null`: `{"full":false}`, `{"full":true}`: `{"full":true}`, `{"full":null}`: `{"full":false}`} {
		if got, err := short(a, []byte(body)); err != nil || string(got) != want {
			t.Errorf("%q: %s %v", body, got, err)
		}
	}
	p, _ := actions.Get("projects")
	if got, _ := short(p, []byte(`{}`)); string(got) != `{}` {
		t.Errorf("projects takes no full: %s", got)
	}
}
