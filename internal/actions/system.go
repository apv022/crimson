package actions

import (
	"cmp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
)

// ActionInfo describes an action for discovery.
type ActionInfo struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Returns string `json:"returns,omitempty"`
	Effect  string `json:"effect,omitempty"`
	// Level is what an agent needs, when that is more than read.
	Level string `json:"level,omitempty"`
	// Asks says that a call waits for the owner: always, or sometimes (code,
	// hardware, another's work).
	Asks string `json:"asksOwner,omitempty"`
	// PersonOnly actions are refused to agents; Why says what to do instead.
	PersonOnly bool           `json:"ownerOnly,omitempty"`
	Why        string         `json:"why,omitempty"`
	Input      map[string]any `json:"input,omitempty"`
	// Description is summary and returns in one text, for other protocols.
	Description string `json:"-"`
}

// Capability describes one operation and whether it can run here.
type Capability struct {
	ID          string         `json:"id"`
	Domain      string         `json:"domain"`
	Title       string         `json:"title"`
	Summary     string         `json:"summary"`
	Risk        op.Risk        `json:"risk,omitempty"`
	Needs       []string       `json:"needs,omitempty"`
	Missing     []string       `json:"missing,omitempty"`
	Input       map[string]any `json:"input,omitempty"`
	Metrics     []op.MetricDoc `json:"metrics,omitempty"`
	Assumptions []string       `json:"assumptions,omitempty"`
	// Form is the parameter schema with titles, units, ranges and order, for
	// building input forms. Input is the same as standard JSON Schema.
	Form *schema.Schema `json:"form,omitempty"`
}

func info(a *Action) ActionInfo {
	i := ActionInfo{Name: a.Name, Summary: a.Summary, Returns: a.Returns, Description: a.Description(), Effect: a.Effect, Level: a.Level, Asks: a.asks(), PersonOnly: a.PersonOnly, Why: a.Why, Input: a.Params.JSONSchema()}
	if a.Level == workspace.LevelRead || a.Owner {
		i.Level = ""
	}
	if a.PersonOnly {
		i.Level, i.Asks = "", ""
	}
	return i
}

// Actions lists the actions that can be called by an owner or by others.
func Actions(person bool) []ActionInfo {
	out := []ActionInfo{}
	for _, a := range All() {
		if a.PersonOnly && !person {
			continue
		}
		out = append(out, info(a))
	}
	return out
}

// ownerTools are what the owner does by hand. They are listed for agents, so
// that none looks for them or for a way around.
var ownerTools = []ActionInfo{
	{Name: "terminal", Summary: "An interactive shell, in Crimson's page.", PersonOnly: true, Why: "A shell takes keystrokes and nobody reviews them one by one. Use run with a script operation, or kernel_run."},
	{Name: "language server", Summary: "Completion and errors while typing, in Crimson's page.", PersonOnly: true, Why: "It serves the editor as you type. Use run with an operation that compiles or checks, or validate."},
}

func (c *Core) capability(o op.Operation, full bool) Capability {
	s := o.Spec()
	cp := Capability{ID: s.ID, Domain: s.Domain, Title: s.Title, Summary: s.Summary, Risk: s.Risk, Needs: s.Needs, Missing: c.toolNeeds(s)}
	if full {
		cp.Input = s.Params.JSONSchema()
		cp.Metrics, cp.Assumptions = s.Metrics, s.Assumptions
	}
	return cp
}

func init() {
	register(&Action{Name: "actions", Summary: "The actions of Crimson, or with name the exact input schema of one: nested parts, units and limits.", Quiet: true,
		Returns: "a list of {name, effect, summary, level, asksOwner}, or one of them with input, a JSON Schema",
		Params:  schema.Obj(schema.F("name", schema.Str("Action").Doc("Only this action, such as run")), schema.F("full", schema.Bool("Input schemas of all (the default for the owner)"))),
		Run: func(c *Call) (any, error) {
			list := append(Actions(true), ownerTools...)
			if name := strings.TrimPrefix(str(c.Args, "name"), "crimson."); name != "" {
				for _, a := range list {
					if a.Name == name {
						if a.PersonOnly && !c.Actor.IsPerson() {
							a.Input = nil
						}
						return a, nil
					}
				}
				return nil, Errorf("not_found", "there is no action %q; without a name this action lists them", name)
			}
			if !wantsFull(c) {
				for i := range list {
					list[i].Input, list[i].Returns, list[i].Why = nil, "", ""
				}
			}
			return list, nil
		}})

	register(&Action{Name: "capabilities", Summary: "Find an operation to run: a simulation, analysis, compiler or measurement. query takes everyday words, domain one area; without them an index of all.", Quiet: true,
		Returns: "operation titles by domain; with query or domain the matches with summary and missing tools",
		Params: schema.Obj(schema.F("query", schema.Str("Words").Doc("Such as motor current or mesh stress")), schema.F("domain", schema.Str("Domain").Doc("Such as robotics, fem or electronics")),
			schema.F("full", schema.Bool("Include input schemas, metrics and assumptions of all matches. capability gives one"))),
		Run: func(c *Call) (any, error) {
			found := search(str(c.Args, "query"), str(c.Args, "domain"))
			full, asked := c.Args["full"].(bool)
			if !full && (asked || !c.Actor.IsPerson()) {
				return briefCapabilities(c, found), nil
			}
			out := []Capability{}
			for _, o := range found {
				out = append(out, c.Core.capability(o, full))
			}
			return map[string]any{"version": c.Core.Version, "operations": out, "kernels": c.Core.kernels()}, nil
		}})

	register(&Action{Name: "capability", Summary: "One operation: the JSON Schema of its input (params of run), its metrics and what it needs.", Quiet: true,
		Returns: "{operation, summary, input (JSON Schema), metrics, missing}",
		Params: schema.Obj(schema.R("operation", schema.Str("Operation").Doc("An id from capabilities, such as robot.simulate")),
			schema.F("form", schema.Bool("Include the form description (units, ranges, order)")), fullField),
		Run: func(c *Call) (any, error) {
			o, ok := op.Get(str(c.Args, "operation"))
			if !ok {
				return nil, noOperation(str(c.Args, "operation"))
			}
			if form, _ := c.Args["form"].(bool); !form && !wantsFull(c) {
				return briefCapability(c.Core, o), nil
			}
			cp := c.Core.capability(o, true)
			if form, _ := c.Args["form"].(bool); form {
				cp.Form = o.Spec().Params
			}
			return cp, nil
		}})

	register(&Action{Name: "file_format", Summary: "The JSON Schema of a file you write: an experiment (robot, world, motors, sensors, control), a study or the requirements.", Quiet: true,
		Returns: "{format, folder, schema}",
		Params: schema.Obj(schema.R("format", schema.OneOf("", fileFormats...)),
			schema.F("part", schema.Str("").Doc("Experiment only. Without it an outline that names the parts; then one or more of them, such as actuators.dc-motor,sensors.encoder,control.joint-trajectory; or all"))),
		Run: func(c *Call) (any, error) { return fileFormat(str(c.Args, "format"), str(c.Args, "part")) }})

	register(&Action{Name: "tools", Summary: "Solver tools found on this computer, their versions, licenses and how to install missing ones.",
		Returns: "{tools, sandbox, os, cpus}", Quiet: true,
		Params: schema.Obj(schema.F("refresh", schema.Bool("Look again"))),
		Run: func(c *Call) (any, error) {
			if r, _ := c.Args["refresh"].(bool); r {
				c.Core.Tools.Reset()
			}
			isolation, err := c.Core.Sandbox.Describe()
			if err != nil {
				isolation = "unavailable: " + err.Error()
			}
			return map[string]any{"tools": c.Core.Tools.Statuses(), "sandbox": isolation,
				"os": runtime.GOOS, "arch": runtime.GOARCH, "cpus": runtime.NumCPU(), "version": c.Core.Version}, nil
		}})

	register(&Action{Name: "check_isolation", Quiet: true,
		Summary: "Test the isolation of solvers from the inside: a program tries to read and change files outside, use the network and reach other processes. Takes a few seconds.",
		Returns: "{isolation, tests: a list of {isolation, used, ok, problem, checks: a list of {name, ok, detail}}}",
		Params:  schema.Obj(),
		Run: func(c *Call) (any, error) {
			how, err := c.Core.Sandbox.Describe()
			if err != nil {
				how = "unavailable: " + err.Error()
			}
			return map[string]any{"isolation": how, "tests": c.Core.Sandbox.SelfTest(c.Ctx)}, nil
		}})

	register(&Action{Name: "settings", Summary: "Settings of this Crimson: isolation, jobs at once, terminal on other devices.", Quiet: true,
		Returns: "{sandbox, concurrency, remoteTerminal}, empty where nothing was set",
		Run:     func(c *Call) (any, error) { return c.Core.Workspace.Settings(), nil }})

	register(&Action{Name: "save_settings", Owner: true, Effect: Write, Change: settingsChange,
		Summary: "Change settings. Isolation and the number of parallel jobs apply after a restart.",
		Returns: "the settings",
		Params: schema.Obj(
			schema.F("remote_terminal", schema.Bool("Offer the terminal to the owner's other devices")),
			schema.F("sandbox", schema.OneOf("Isolation", sandbox.ModeAuto, sandbox.ModeRequired, sandbox.ModeOff)),
			schema.F("concurrency", schema.Int("Jobs run at once").Range(1, 64)),
		),
		Run: func(c *Call) (any, error) {
			_, s := wantedSettings(c)
			if err := c.Core.Workspace.SetSettings(s); err != nil {
				return nil, err
			}
			return s, nil
		}})

	register(&Action{Name: "activity", Summary: "Recent changes and who made them.",
		Returns: "a list of {time, actor, action, summary, error}", Quiet: true,
		Params: schema.Obj(schema.F("project", schema.Str("Only this project")), schema.F("limit", schema.Int("Limit").With(100).Range(1, 1000))),
		Run: func(c *Call) (any, error) {
			want := str(c.Args, "project")
			if want != "" {
				p, err := openArg(c)
				if err != nil {
					return nil, err
				}
				want = p.ID
			}
			limit := int(c.Args["limit"].(float64))
			out := []workspace.Activity{}
			for _, a := range c.Core.Workspace.Recent(2000) {
				if !c.Core.seesActivity(c.Actor, c.Access, a) {
					continue
				}
				if want != "" && a.Project != want {
					if c.Core.projectID(a.Project) != want {
						continue
					}
				}
				if out = append(out, a); len(out) >= limit {
					break
				}
			}
			return out, nil
		}})

	register(&Action{Name: "approvals", Summary: "Requests waiting for the owner (or all with status \"all\"). An agent sees its own and those in its projects.",
		Returns: "a list of {id, status, action, summary}", Quiet: true,
		Params: schema.Obj(schema.F("status", schema.Pick("Status", workspace.Pending, workspace.Approved, workspace.Denied, workspace.Expired, workspace.Withdrawn, "all"))),
		Run: func(c *Call) (any, error) {
			s := str(c.Args, "status")
			if s == "all" {
				s = ""
			}
			out := []workspace.Approval{}
			for _, a := range c.Core.Workspace.Approvals(s) {
				if a, ok := c.Core.approvalFor(c.Actor, c.Access, a); ok {
					if c.Access != nil { // the approval action has them
						a.Args, a.Preview, a.Change, a.Inputs, a.Request = nil, nil, nil, nil, ""
					}
					out = append(out, a)
				}
			}
			return out, nil
		}})

	register(&Action{Name: "approval", Summary: "One approval request and, once decided, its outcome.",
		Returns: "{id, status, run or result or error}; status is pending, approved, denied, expired or withdrawn", Quiet: true,
		Params: schema.Obj(schema.R("id", schema.Str("Approval id"))),
		Run: func(c *Call) (any, error) {
			a, err := c.Core.Workspace.Approval(str(c.Args, "id"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			a, ok := c.Core.approvalFor(c.Actor, c.Access, a)
			if !ok {
				return nil, Errorf("not_found", "no approval %q", str(c.Args, "id"))
			}
			return a, nil
		}})

	for _, d := range []struct {
		name, summary string
		yes           bool
	}{{"approve", "Approve a waiting request. Its files are checked to be unchanged.", true}, {"deny", "Deny a waiting request.", false}} {
		register(&Action{Name: d.name, Effect: Write, PersonOnly: true, Summary: d.summary, Quiet: true,
			Returns: "the request with its outcome",
			Why:     "Nobody approves for the owner, and no agent its own request. Poll approval, or take a request back with approval_withdraw.",
			Params:  schema.Obj(schema.R("id", schema.Str("Approval id"))),
			Run: func(c *Call) (any, error) {
				return c.Core.Decide(c.Ctx, c.Actor, str(c.Args, "id"), d.yes)
			}})
	}

	register(&Action{Name: "kernel_run", Effect: Write, Summary: "Run code in the project's persistent kernel. Variables stay between calls.", Level: workspace.LevelRun,
		Returns: "{stdout, error, variables, views}, or {approval, status} while the owner has to agree",
		Params: schema.Obj(projectParam, schema.R("language", schema.Str("Language").Doc("See capabilities.kernels")),
			schema.R("code", &schema.Schema{Type: schema.String, Title: "Code", Format: "code"})),
		Risk: func(*Call) (op.Risk, error) { return op.Code, nil },
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			code := str(c.Args, "code")
			if len(code) > 1<<20 {
				return nil, Errorf("bad_request", "the code is too long")
			}
			r, err := c.Core.Kernels.Exec(c.Ctx, p, str(c.Args, "language"), code)
			if err != nil {
				return nil, Errorf(Code(err), "%v", err)
			}
			return r, nil
		}})

	kernelArgs := schema.Obj(projectParam, schema.R("language", schema.Str("Language")))
	register(&Action{Name: "kernel_interrupt", Effect: Write, Level: workspace.LevelRun, Summary: "Stop the running cell.",
		Returns: "{interrupted}", Params: kernelArgs,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Kernels.Interrupt(p, str(c.Args, "language")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"interrupted": true}, nil
		}})
	register(&Action{Name: "kernel_reset", Effect: Write, Level: workspace.LevelRun, Summary: "Forget a kernel's variables by stopping it.",
		Returns: "{reset}", Params: kernelArgs,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Kernels.Reset(p, str(c.Args, "language")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"reset": true}, nil
		}})
}

func wantedSettings(c *Call) (was, now workspace.Settings) {
	was = c.Core.Workspace.Settings()
	now = was
	if v, ok := c.Args["remote_terminal"].(bool); ok {
		now.RemoteTerminal = v
	}
	if v := str(c.Args, "sandbox"); v != "" {
		now.Sandbox = v
	}
	if v, ok := c.Args["concurrency"].(float64); ok {
		now.Concurrency = int(v)
	}
	return was, now
}

func settingsChange(c *Call) ([]string, error) {
	was, now := wantedSettings(c)
	var lines []string
	add := func(what, a, b string) {
		if a != b {
			lines = append(lines, what+": "+a+" → "+b)
		}
	}
	mode := func(s string) string {
		switch cmp.Or(s, sandbox.ModeAuto) {
		case sandbox.ModeOff:
			return "off (solvers and project code could read your files and use the network)"
		case sandbox.ModeRequired:
			return "required"
		}
		return "automatic (used when it works)"
	}
	count := func(n int) string {
		if n == 0 {
			return "automatic"
		}
		return strconv.Itoa(n)
	}
	add("Isolation of solvers and code, after a restart", mode(was.Sandbox), mode(now.Sandbox))
	add("Jobs at once, after a restart", count(was.Concurrency), count(now.Concurrency))
	add("Terminal on your other devices", yes(was.RemoteTerminal), yes(now.RemoteTerminal))
	if len(lines) == 0 {
		return nil, Errorf("bad_request", "no setting would change; settings shows them")
	}
	return lines, nil
}

type kernelInfo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Missing string `json:"missing,omitempty"`
}

func (c *Core) kernels() []kernelInfo {
	out := []kernelInfo{}
	for _, l := range kernel.Languages() {
		k := kernelInfo{ID: l.ID(), Title: l.Title()}
		if err := l.Available(c.Tools); err != nil {
			k.Missing = err.Error()
		}
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
