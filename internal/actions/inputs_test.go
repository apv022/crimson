package actions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
)

// The schemas name exactly the fields of the Go types that they become, with
// fitting types.
func TestInputSchemasFitTheirTypes(t *testing.T) {
	kinds := map[reflect.Kind][]string{reflect.String: {schema.String}, reflect.Int: {schema.Integer}, reflect.Bool: {schema.Boolean},
		reflect.Map: {schema.Object}, reflect.Slice: {schema.Array}, reflect.Pointer: {schema.Object}, reflect.Interface: {schema.Any}}
	var same func(where string, s *schema.Schema, typ reflect.Type)
	same = func(where string, s *schema.Schema, typ reflect.Type) {
		var names []string
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			names = append(names, name)
			p := s.Properties[name]
			if p == nil {
				t.Errorf("%s.%s: not in the schema", where, name)
				continue
			}
			ft := typ.Field(i).Type
			if !slices.Contains(kinds[ft.Kind()], p.Type) {
				t.Errorf("%s.%s: %s in the schema, %s in Go", where, name, p.Type, ft)
			}
			switch {
			case ft.Kind() == reflect.Pointer:
				same(where+"."+name, p, ft.Elem())
			case ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct:
				same(where+"."+name+"[]", p.Items, ft.Elem())
			}
		}
		for _, n := range s.Names() {
			if !slices.Contains(names, n) {
				t.Errorf("%s.%s: in the schema, not in Go", where, n)
			}
		}
	}
	same("study", studySchema(), reflect.TypeFor[study.Study]())
	same("requirement", requirementSchema(), reflect.TypeFor[checks.Check]())
	same("requirements", requirementsSchema(), reflect.TypeFor[requirementsDoc]())
	run, _ := Get("run")
	for name, typ := range map[string]reflect.Type{"sweep": reflect.TypeFor[study.Sweep](), "optimize": reflect.TypeFor[study.Optimize](), "convergence": reflect.TypeFor[study.Convergence]()} {
		same("run."+name, run.Params.Properties[name], typ)
	}
	same("run.checks[]", run.Params.Properties["checks"].Items, reflect.TypeFor[checks.Check]())
	same("run.then[]", run.Params.Properties["then"].Items, reflect.TypeFor[study.Stage]())
}

// Every study and requirements file of the examples passes the schema, and
// comes out of it as it went in.
func TestExamplesFitTheSchemas(t *testing.T) {
	n := 0
	for pattern, s := range map[string]*schema.Schema{"../../examples/*/studies/*.json": studySchema(), "../../examples/*/requirements.json": requirementsSchema()} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				t.Fatal(err)
			}
			out, err := s.ResolveObject(m)
			if err != nil {
				t.Errorf("%s: %v", f, err)
			} else if !reflect.DeepEqual(out, m) {
				t.Errorf("%s: changed by its schema:\n%v\n%v", f, m, out)
			}
			n++
		}
	}
	if n < 50 {
		t.Errorf("only %d files", n)
	}
}

// A wrong call is refused at the door, in words that name the place, what is
// allowed there, and where the schema is.
func TestTypedErrors(t *testing.T) {
	c := newCore(t)
	id := do(t, c, agent, "project_create", map[string]any{"name": "P"})["id"].(string)
	call := func(action, args string) error {
		_, err := c.Dispatch(t.Context(), agent, action, []byte(strings.Replace(args, "{", `{"project":"`+id+`",`, 1)))
		return err
	}
	for _, x := range []struct{ action, args, code, want string }{
		{"run", `{"operation":"act.safe","sweep":{"values":[1]}}`, "bad_request", "sweep.param: is required"},
		{"run", `{"operation":"act.safe","sweep":{"param":"x","steps":"many"}}`, "bad_request", "sweep.steps: expected a number"},
		{"run", `{"operation":"act.safe","optimize":{"param":"x","from":1,"to":2,"metric":"square","goal":"least"}}`, "bad_request", "optimize.goal: must be one of min, max, target"},
		{"run", `{"operation":"act.safe","convergence":{"metric":"square","size":"m"}}`, "bad_request", "convergence.size: must be one of h, n"},
		{"run", `{"operation":"act.safe","checks":[{"metric":"square","op":"<=","value":1},{"metric":"square","op":"=<","value":1}]}`, "bad_request", "checks[1].op: must be one of <=, >=, <, >, ==, within, between"},
		{"run", `{"operation":"act.safe","checks":[{"metric":"square","op":"<=","limit":1}]}`, "bad_request", "checks[0].limit: unknown parameter (known: "},
		{"run", `{"operation":"act.safe","then":[{"operation":"act.safe"}]}`, "bad_request", "then[0].id: is required"},
		{"run", `{"operation":"act.safe","sweep":1}`, "bad_request", `actions action with name "run" has the input schema`},
		{"run", `{"operation":"act.safe","params":{"x":"5 V"}}`, "bad_request", "params.x: expected m"},
		{"run", `{"operation":"act.safe","params":{"y":1}}`, "bad_request", `capability with operation "act.safe" has the input schema`},
		{"run", `{"operation":"act.saf"}`, "not_found", "near it: act.code, "},
		{"save_study", `{"study":"s","definition":{"operation":"act.safe","params":{"x":"5 V"}}}`, "bad_request", "params.x: expected m"},
		{"save_study", `{"study":"s","definition":{"title":"no operation"}}`, "bad_request", "definition.operation: is required"},
		{"save_study", `{"study":"s","definition":{"operation":"act.nope"}}`, "not_found", "there is no operation"},
		{"save_study", `{"study":"s","definition":{"operation":"act.safe","format":"crimson-study/9"}}`, "bad_request", "definition.format: must be one of crimson-study/1"},
		{"save_requirements", `{"requirements":[{"metric":"m","op":"<","value":1}]}`, "bad_request", "requirements[0].study: is required"},
		{"save_requirements", `{"requirements":[{"metric":"m","op":"<","value":true,"study":"s"}]}`, "bad_request", "requirements[0].value: expected number or string or array, got true or false"},
		{"capability", `{"operation":"x"}`, "bad_request", "project: unknown parameter"},
	} {
		err := call(x.action, x.args)
		if err == nil || Code(err) != x.code || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s %s\n got %v\nwant %s: %s", x.action, x.args, err, x.code, x.want)
		}
	}
	// The owner's page finds the field by what the message starts with.
	if _, err := tryDo(c, person, "validate", map[string]any{"project": id, "operation": "act.safe", "params": map[string]any{"x": "5 V"}}); err == nil || !strings.HasPrefix(err.Error(), "x: expected m") || strings.Contains(err.Error(), "schema") || Code(err) != "bad_request" {
		t.Errorf("for the page: %v", err)
	}
	// What passed before the input was typed still does.
	for _, args := range []string{
		`{"operation":"act.safe","sweep":{},"optimize":{},"convergence":{},"checks":[],"then":[]}`,
		`{"operation":"act.safe","sweep":null,"checks":null,"params":null}`,
		`{"operation":"act.safe","sweep":{"param":"x","values":["1 m","30 mm"],"from":null,"steps":0}}`,
		`{"operation":"act.safe","sweep":{"param":"x","from":"1 m","to":"2 m","steps":3.0,"log":true},"convergence":{"metric":"square","size":""}}`,
		`{"operation":"act.safe","optimize":{"param":"x","from":1,"to":"2 m","metric":"square","goal":"target","target":"2 m^2","runs":4}}`,
		`{"operation":"act.safe","checks":[{"metric":"square","op":"between","value":[1,"9 m^2"],"tolerance":""}],"timeout":"1 min"}`,
	} {
		if err := call("validate", args); err != nil {
			t.Errorf("validate %s: %v", args, err)
		}
	}
	full := `{"study":"s","definition":{"id":"s","operation":"act.safe","params":{"x":"300 mm"},"assumptions":["one"],"checks":[{"metric":"square","op":"<=","value":"1 m^2","text":"t"}],"then":[{"id":"b","operation":"act.safe","params":{"x":"1 m"},"from":[{"param":"x","metric":"square"}]}]}}`
	if err := call("save_study", full); err != nil {
		t.Error(err)
	}
	// It is kept as written, and what study gives back can be saved again.
	back := do(t, c, agent, "study", map[string]any{"project": id, "study": "s"})
	if back["params"].(map[string]any)["x"] != "300 mm" || back["sweep"] != nil {
		t.Errorf("study %v", back)
	}
	do(t, c, agent, "save_study", map[string]any{"project": id, "study": "s", "definition": back})
}

// run takes a chain of stages without a study file.
func TestRunWithStages(t *testing.T) {
	c := newCore(t)
	id := do(t, c, agent, "project_create", map[string]any{"name": "P"})["id"].(string)
	args := map[string]any{"project": id, "operation": "act.safe", "params": map[string]any{"x": "2 m"}, "wait": 30,
		"then": []any{map[string]any{"id": "b", "operation": "act.safe", "params": map[string]any{"x": "1 m"}}}}
	r := do(t, c, agent, "run", args)
	if s := strings.Join(texts(r["summary"]), "\n"); r["status"] != "succeeded" || !strings.Contains(s, "stages below") {
		t.Fatalf("chain %v", r)
	}
	// A stage that runs code makes the whole call wait for the owner.
	args["then"] = []any{map[string]any{"id": "b", "operation": "act.code"}}
	if r := do(t, c, agent, "run", args); r["status"] != "pending" {
		t.Errorf("a stage with code ran unasked: %v", r)
	}
	if _, err := tryDo(c, person, "retry", map[string]any{"project": id, "run": r["run"]}); err == nil || !strings.Contains(err.Error(), "start it again with run") {
		t.Errorf("retry %v", err)
	}
}

func texts(v any) (out []string) {
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return
}

func TestDiscovery(t *testing.T) {
	c := newCore(t)
	size := func(v any) int { b, _ := json.Marshal(v); return len(b) }
	index := do(t, c, agent, "capabilities", map[string]any{})
	if index["operations"] != nil || !strings.Contains(strings.Join(texts(index["domains"].(map[string]any)["test"]), " "), "act.safe: act.safe") {
		t.Errorf("index %v", index)
	}
	found := do(t, c, agent, "capabilities", map[string]any{"query": "linked"})["operations"].([]any)
	if found[0].(map[string]any)["id"] != "act.linked" || found[0].(map[string]any)["risk"] != "code" {
		t.Errorf("found %v", found)
	}
	// Everyday words find the operation that a person would name.
	for q, want := range map[string]string{"simulate a robot arm with motors": "robot.simulate", "check a URDF": "model.inspect", "drone": "robot.simulate", "stress in a beam": "fem.static",
		"pendulum": "physics.pendulum", "fit a curve to data": "data.fit", "pressure drop in a pipe": "cfd.channel", "solve differential equation": "math.ode", "flash an arduino": "avr.flash"} {
		hits := do(t, c, agent, "capabilities", map[string]any{"query": q})["operations"].([]any)
		at := slices.IndexFunc(hits, func(h any) bool { return h.(map[string]any)["id"] == want })
		if at < 0 || at > 1 || len(hits) > maxMatches {
			t.Errorf("%q: %s is at %d of %d", q, want, at, len(hits))
		}
	}
	if none := do(t, c, agent, "capabilities", map[string]any{"query": "xyzzy"}); len(none["operations"].([]any)) != 0 || !strings.Contains(none["next"].(string), "test") {
		t.Errorf("none %v", none)
	}
	// The owner's pages and CLI keep the list they had.
	if all := do(t, c, person, "capabilities", map[string]any{}); len(all["operations"].([]any)) != len(op.All()) || all["kernels"] == nil {
		t.Errorf("all %v", all)
	}
	one := do(t, c, agent, "capability", map[string]any{"operation": "act.safe"})
	x := one["input"].(map[string]any)["properties"].(map[string]any)["x"].(map[string]any)
	if x["default"] != "2 m" || !slices.Equal(texts(x["type"]), []string{"number", "string"}) || !strings.Contains(x["description"].(string), "number in m") {
		t.Errorf("capability %v", one)
	}
	list := do(t, c, agent, "actions", map[string]any{})
	run := do(t, c, agent, "actions", map[string]any{"name": "crimson.run"})
	if size(list) > 10_000 || list["list"].([]any)[0].(map[string]any)["input"] != nil || run["input"].(map[string]any)["properties"].(map[string]any)["sweep"] == nil {
		t.Errorf("actions: %d bytes", size(list))
	}
	for format, want := range map[string]string{"experiment": "timestep", "study": "convergence", "requirements": "tolerance"} {
		if f := do(t, c, agent, "file_format", map[string]any{"format": format}); !strings.Contains(string(must(json.Marshal(f))), want) {
			t.Errorf("%s: %v", format, f)
		}
	}
	if _, err := tryDo(c, agent, "file_format", map[string]any{"format": "experiment", "part": "motors"}); Code(err) != "not_found" {
		t.Error(err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// What the owner alone may do is refused to an agent, with the reason and what
// to do instead; what the owner decides becomes a request, whatever the agent
// and the project were given.
func TestOwnerOnly(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"]
	do(t, c, person, "project_trust", map[string]any{"project": id, "agent_code": true})
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "level": "code", "projects": []any{id}})
	do(t, c, person, "agent_set", map[string]any{"agent": agent.ID, "kind": "app", "level": "code", "projects": []any{id}})
	before, _ := os.ReadFile(filepath.Join(c.Workspace.Dir, "workspace.json"))
	calls := map[string]map[string]any{
		"agent_revoke": {"agent": "raygent"}, "agent_set": {"agent": "raygent", "projects": []any{"*"}, "level": "run"}, "agent_token": {"agent": "raygent"},
		"project_forget": {"project": id}, "project_open": {"path": t.TempDir()}, "project_trust": {"project": id, "agent_code": false}, "save_settings": {"sandbox": "off"},
	}
	var refused, asked []string
	for _, a := range All() {
		for _, who := range []string{"agent", "app"} {
			actor := agent
			actor.Kind = who
			switch {
			case a.PersonOnly:
				if _, err := tryDo(c, actor, a.Name, map[string]any{"id": "x"}); Code(err) != "forbidden" || a.Why == "" || !strings.Contains(err.Error(), a.Why) {
					t.Errorf("%s as %s: %v", a.Name, who, err)
				}
			case a.Owner:
				for how, call := range map[string]func() (any, error){
					"called": func() (any, error) { return tryDo(c, actor, a.Name, calls[a.Name]) },
					"approved elsewhere": func() (any, error) {
						b, _ := json.Marshal(calls[a.Name])
						return c.DispatchApproved(t.Context(), actor, a.Name, b)
					},
				} {
					if out, err := call(); err != nil {
						t.Errorf("%s as %s, %s: %v", a.Name, who, how, err)
					} else if _, ok := out.(*Pending); !ok {
						t.Errorf("%s as %s, %s, was done without the owner: %v", a.Name, who, how, out)
					}
				}
			}
		}
		if a.PersonOnly {
			refused = append(refused, a.Name)
			if d := do(t, c, agent, "actions", map[string]any{"name": a.Name}); d["ownerOnly"] != true || d["why"] == "" {
				t.Errorf("%s as an agent reads it: %v", a.Name, d)
			}
		} else if a.Owner {
			asked = append(asked, a.Name)
			if d := do(t, c, agent, "actions", map[string]any{"name": a.Name}); d["asksOwner"] != "always" || d["input"] == nil {
				t.Errorf("%s as an agent reads it: %v", a.Name, d)
			}
		}
		if a.Returns == "" {
			t.Errorf("%s does not say what it returns", a.Name)
		}
	}
	if want := []string{"approve", "deny"}; !slices.Equal(refused, want) {
		t.Errorf("refused: %v, want %v", refused, want)
	}
	if len(asked) != len(calls) {
		t.Errorf("always asked: %v, and the test knows %d", asked, len(calls))
	}
	if after, _ := os.ReadFile(filepath.Join(c.Workspace.Dir, "workspace.json")); !sameButSeen(before, after) {
		t.Errorf("something changed without the owner:\n%s\n%s", before, after)
	}
}

var seenAt = regexp.MustCompile(`"seen": "[^"]*",?`)

func sameButSeen(a, b []byte) bool {
	clean := func(x []byte) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(seenAt.ReplaceAllString(string(x), ""), ",", "")), " ")
	}
	return clean(a) == clean(b)
}
