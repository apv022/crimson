package actions

import (
	"runtime"
	"sort"
	"strings"

	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
)

// ActionInfo describes an action for discovery.
type ActionInfo struct {
	Name       string         `json:"name"`
	Summary    string         `json:"summary"`
	Effect     string         `json:"effect"`
	PersonOnly bool           `json:"ownerOnly,omitempty"`
	Input      map[string]any `json:"input"`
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

// Actions lists actions available to an actor.
func Actions(person bool) []ActionInfo {
	out := []ActionInfo{}
	for _, a := range All() {
		if a.PersonOnly && !person {
			continue
		}
		out = append(out, ActionInfo{Name: a.Name, Summary: a.Summary, Effect: a.Effect, PersonOnly: a.PersonOnly, Input: a.Params.JSONSchema()})
	}
	return out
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
	register(&Action{Name: "actions", Summary: "Every action with its input schema.", Quiet: true,
		Run: func(c *Call) (any, error) { return Actions(c.Actor.IsPerson()), nil }})

	register(&Action{Name: "capabilities", Summary: "The operations Crimson can run, and which tools are missing for each.", Quiet: true,
		Params: schema.Obj(schema.F("domain", schema.Str("Domain")), schema.F("full", schema.Bool("Include input schemas, metrics and assumptions"))),
		Run: func(c *Call) (any, error) {
			full, _ := c.Args["full"].(bool)
			domain := str(c.Args, "domain")
			out := []Capability{}
			for _, o := range op.All() {
				if domain != "" && o.Spec().Domain != domain {
					continue
				}
				out = append(out, c.Core.capability(o, full))
			}
			return map[string]any{"version": c.Core.Version, "operations": out, "kernels": c.Core.kernels()}, nil
		}})

	register(&Action{Name: "capability", Summary: "One operation: its parameters, metrics and tool status.", Quiet: true,
		Params: schema.Obj(schema.R("operation", schema.Str("Operation")), schema.F("form", schema.Bool("Include the form description (units, ranges, order)")), fullField),
		Run: func(c *Call) (any, error) {
			o, ok := op.Get(str(c.Args, "operation"))
			if !ok {
				var near []string
				for _, x := range op.All() {
					if strings.Contains(x.Spec().ID, str(c.Args, "operation")) {
						near = append(near, x.Spec().ID)
					}
				}
				return nil, Errorf("not_found", "there is no operation %q %s", str(c.Args, "operation"), strings.Join(near, ", "))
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

	register(&Action{Name: "tools", Summary: "Solver tools found on this computer, their versions, licenses and how to install missing ones.", Quiet: true,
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

	register(&Action{Name: "settings", PersonOnly: true, Summary: "Settings of this Crimson.", Quiet: true,
		Run: func(c *Call) (any, error) { return c.Core.Workspace.Settings(), nil }})

	register(&Action{Name: "save_settings", PersonOnly: true, Effect: Write,
		Summary: "Change settings. Isolation and the number of parallel jobs apply after a restart.",
		Params: schema.Obj(
			schema.F("remote_terminal", schema.Bool("Offer the terminal to the owner's other devices")),
			schema.F("sandbox", schema.Pick("Isolation", sandbox.ModeAuto, sandbox.ModeRequired, sandbox.ModeOff)),
			schema.F("concurrency", schema.Int("Jobs run at once").Range(1, 64)),
		),
		Run: func(c *Call) (any, error) {
			s := c.Core.Workspace.Settings()
			if v, ok := c.Args["remote_terminal"].(bool); ok {
				s.RemoteTerminal = v
			}
			if v := str(c.Args, "sandbox"); v != "" {
				s.Sandbox = v
			}
			if v, ok := c.Args["concurrency"].(float64); ok {
				s.Concurrency = int(v)
			}
			if err := c.Core.Workspace.SetSettings(s); err != nil {
				return nil, err
			}
			return s, nil
		}})

	register(&Action{Name: "activity", Summary: "Recent changes and who made them.", Quiet: true,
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
				if want != "" && a.Project != want {
					if p, _, err := c.Core.Workspace.Project(a.Project); err != nil || p.ID != want {
						continue
					}
				}
				if out = append(out, a); len(out) >= limit {
					break
				}
			}
			return out, nil
		}})

	register(&Action{Name: "approvals", Summary: "Requests from agents waiting for the owner (or all with status \"all\").", Quiet: true,
		Params: schema.Obj(schema.F("status", schema.Pick("Status", workspace.Pending, workspace.Approved, workspace.Denied, "expired", "all"))),
		Run: func(c *Call) (any, error) {
			s := str(c.Args, "status")
			if s == "all" {
				s = ""
			}
			return c.Core.Workspace.Approvals(s), nil
		}})

	register(&Action{Name: "approval", Summary: "One approval request and, once decided, its outcome.", Quiet: true,
		Params: schema.Obj(schema.R("id", schema.Str("Approval id"))),
		Run: func(c *Call) (any, error) {
			a, err := c.Core.Workspace.Approval(str(c.Args, "id"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			return a, nil
		}})

	for _, d := range []struct {
		name, summary string
		yes           bool
	}{{"approve", "Approve a waiting request. Its files are checked to be unchanged.", true}, {"deny", "Deny a waiting request.", false}} {
		register(&Action{Name: d.name, Effect: Write, PersonOnly: true, Summary: d.summary, Quiet: true,
			Params: schema.Obj(schema.R("id", schema.Str("Approval id"))),
			Run: func(c *Call) (any, error) {
				return c.Core.Decide(c.Ctx, c.Actor, str(c.Args, "id"), d.yes)
			}})
	}

	register(&Action{Name: "kernel_run", Effect: Write, Summary: "Run code in the project's persistent kernel. Variables stay between calls.",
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
	register(&Action{Name: "kernel_interrupt", Effect: Write, Summary: "Stop the running cell.", Params: kernelArgs,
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
	register(&Action{Name: "kernel_reset", Effect: Write, Summary: "Forget a kernel's variables by stopping it.", Params: kernelArgs,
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
