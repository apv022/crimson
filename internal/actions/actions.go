// Package actions is Crimson's single command model. Every meaningful thing
// a person, Raygent or another agent can do is an Action with a typed input,
// an effect and a risk. The web UI, the CLI, the Sol app and the MCP bridge
// all dispatch here, so permissions and the activity log are in one place.
package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
	"github.com/apv022/crimson/internal/workspace"
)

// Effects, as in the Sol app manifest.
const (
	Read        = "read"
	Write       = "write"
	Destructive = "destructive"
)

// Core is everything actions work with.
type Core struct {
	Workspace *workspace.Workspace
	Jobs      *jobs.Manager
	Kernels   *kernel.Manager
	Hub       *events.Hub
	Tools     *tools.Registry
	Sandbox   *sandbox.Runner
	Version   string

	packs packJobs
}

// New wires a core. Sandbox mode and concurrency come from settings.
func New(w *workspace.Workspace, version string) *Core {
	settings := w.Settings()
	hub := events.NewHub()
	reg := tools.NewRegistry()
	sb := sandbox.New(settings.Sandbox)
	if state, err := project.Canonical(w.Dir); err == nil {
		sb.Hide = []string{state}
	}
	m := jobs.NewManager(hub, reg, sb, settings.Concurrency)
	m.Build = version
	c := &Core{Workspace: w, Jobs: m, Kernels: kernel.NewManager(reg, sb), Hub: hub, Tools: reg, Sandbox: sb, Version: version}
	c.packsChanged()
	return c
}

// Close stops jobs and kernels.
func (c *Core) Close(ctx context.Context) {
	c.packs.stop()
	c.Jobs.Close(ctx)
	c.Kernels.Close()
}

// OpenProject registers (when needed) and recovers a project.
func (c *Core) OpenProject(dir string) (*project.Project, error) {
	p, err := c.Workspace.Register(dir)
	if err != nil {
		return nil, err
	}
	_, _ = c.Jobs.Recover(p)
	return p, nil
}

// Call is one invocation of an action.
type Call struct {
	Ctx   context.Context
	Core  *Core
	Actor jobs.Actor
	// Approved is set when the owner already approved this call (in Crimson's
	// queue or in Sol's inbox).
	Approved bool
	Args     map[string]any
	// Access is what the owner lets an agent do; nil for the owner.
	Access *workspace.Agent
	// Reviewed is the approval this call runs under, when it came from
	// Crimson's queue. The call must still be what the approver saw.
	Reviewed *workspace.Approval
	Action   *Action

	req *jobs.Request // what the call starts, read once; see requestFor
}

// Action is one typed command.
type Action struct {
	Name    string
	Summary string
	// Returns says in a few words what the answer holds, for agents.
	Returns string
	Params  *schema.Schema
	Effect  string
	// PersonOnly actions are never available to agents or other apps.
	PersonOnly bool
	// Why says to an agent why not, and what to do instead.
	Why string
	// Owner actions are the owner's to decide. Anyone else may call them, and
	// that always files a request, whatever the project is trusted with.
	Owner bool
	// Level is what an agent needs; by default read for reads, edit for the rest.
	Level string
	// Asks says that this call of an otherwise harmless action needs the owner.
	Asks func(c *Call) (bool, error)
	// Change says in lines what a call would change, for the owner to read. An
	// approval holds only as long as it would still say the same. It may make
	// arguments definite, such as a name that could come to mean something else.
	Change func(c *Call) ([]string, error)
	// Hidden actions are for the UI and are not offered to agents.
	Hidden bool
	// Quiet actions are not written to the activity log.
	Quiet bool
	// Risk reports what this particular call could do; nil means op.Safe.
	Risk func(c *Call) (op.Risk, error)
	Run  func(c *Call) (any, error)
}

// Description is what an agent reads about the action.
func (a *Action) Description() string {
	if a.Returns == "" {
		return a.Summary
	}
	return strings.TrimSuffix(a.Summary, ".") + ". Returns " + a.Returns + "."
}

var registry = map[string]*Action{}

func register(a *Action) {
	if _, dup := registry[a.Name]; dup {
		panic("duplicate action " + a.Name)
	}
	if a.Params == nil {
		a.Params = schema.Obj()
	}
	if a.Effect == "" {
		a.Effect = Read
	}
	if a.Level == "" {
		a.Level = workspace.LevelEdit
		if a.Effect == Read {
			a.Level = workspace.LevelRead
		}
	}
	registry[a.Name] = a
}

// Get returns an action.
func Get(name string) (*Action, bool) {
	a, ok := registry[name]
	return a, ok
}

// All lists actions sorted by name.
func All() []*Action {
	out := make([]*Action, 0, len(registry))
	for _, a := range registry {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Error carries a machine-readable code.
type Error struct {
	Code string // bad_request, not_found, forbidden, unavailable, conflict, approval
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Errorf builds an *Error.
func Errorf(code, format string, a ...any) error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Code classifies any error for transports.
func Code(err error) string {
	var e *Error
	var m *tools.MissingError
	var se *schema.Error
	switch {
	case errors.As(err, &e):
		return e.Code
	case errors.As(err, &m):
		return "unavailable"
	case errors.As(err, &se):
		return "bad_request"
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "there is no ") || strings.HasPrefix(msg, "no project") || strings.HasPrefix(msg, "no approval") {
		return "not_found"
	}
	return "bad_request"
}

// Pending is returned instead of a result when the owner must approve first.
type Pending struct {
	Approval string `json:"approval"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

// Dispatch runs the named action for an actor. args is a JSON object.
func (c *Core) Dispatch(ctx context.Context, actor jobs.Actor, name string, args []byte) (any, error) {
	return c.dispatch(ctx, actor, name, args, how{})
}

// DispatchAsking is Dispatch for a caller who says to be the owner but may be
// an agent in the owner's shell, as with sol do: what only the owner decides is
// asked in Crimson's queue.
func (c *Core) DispatchAsking(ctx context.Context, actor jobs.Actor, name string, args []byte) (any, error) {
	return c.dispatch(ctx, actor, name, args, how{ask: true})
}

// DispatchApproved runs a call that the owner already approved elsewhere
// (Sol's inbox), keeping the actor in the records.
func (c *Core) DispatchApproved(ctx context.Context, actor jobs.Actor, name string, args []byte) (any, error) {
	return c.dispatch(ctx, actor, name, args, how{approved: true})
}

// how a call came.
type how struct {
	ask      bool                // see DispatchAsking
	approved bool                // the owner agreed
	reviewed *workspace.Approval // to this request in Crimson's queue
}

func (c *Core) dispatch(ctx context.Context, actor jobs.Actor, name string, raw []byte, h how) (any, error) {
	a, ok := Get(name)
	if !ok {
		return nil, Errorf("not_found", "there is no action %q; the actions action lists them", name)
	}
	if a.PersonOnly && !actor.IsPerson() {
		return nil, Errorf("forbidden", "%s is for the owner only. %s", name, a.Why)
	}
	m := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if len(raw) > 8<<20 {
			return nil, Errorf("bad_request", "arguments are too large")
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, Errorf("bad_request", "arguments are not a JSON object: %v", err)
		}
	}
	resolved, err := a.Params.ResolveObject(m)
	if err != nil {
		where := ""
		if guided(actor, m) {
			where = fmt.Sprintf("; the actions action with name %q has the input schema", name)
		}
		return nil, Errorf("bad_request", "%s: %v%s", name, err, where)
	}
	call := &Call{Ctx: ctx, Core: c, Actor: actor, Approved: h.approved, Args: resolved, Reviewed: h.reviewed, Action: a}
	if !actor.IsPerson() {
		if err := c.admit(call, m); err != nil {
			return nil, err
		}
	}
	// Nothing but a request that the owner read in Crimson opens an owner's
	// action to others: Sol's inbox shows the arguments, not what they change.
	if a.Owner && h.reviewed == nil && (h.ask || !actor.IsPerson()) || !actor.IsPerson() && !h.approved {
		if pending, err := c.gate(call, m); err != nil || pending != nil {
			return pending, err
		}
	}
	if !actor.IsPerson() {
		call.Ctx = sandbox.ForAgent(ctx)
	}
	if h.reviewed != nil && a.Change != nil {
		if lines, err := call.changes(); err != nil {
			return nil, err
		} else if changePrint(lines) != h.reviewed.Request {
			return nil, Errorf("conflict", "what this request would change is not what was reviewed any more; ask again")
		}
	}
	out, err := a.Run(call)
	if !a.Quiet && (a.Effect != Read || !actor.IsPerson()) {
		act := workspace.Activity{Time: time.Now().UTC(), Actor: actor.String(), Action: name, Project: c.projectID(str(resolved, "project")), Summary: summarize(name, resolved)}
		if err != nil {
			act.Error = err.Error()
		}
		act.Run = runOf(out)
		c.Workspace.Record(act)
		c.Hub.Publish(events.Event{Type: "activity", Project: act.Project, Run: act.Run, Data: act})
	}
	return out, err
}

// gate files an approval when an agent asks for something risky.
func (c *Core) gate(call *Call, raw map[string]any) (any, error) {
	a := call.Action
	risk := op.Safe
	if a.Risk != nil {
		r, err := a.Risk(call)
		if err != nil {
			return nil, err
		}
		risk = r
	}
	need := risk != op.Safe || a.Effect == Destructive || a.Owner
	if !need && a.Asks != nil {
		asks, err := a.Asks(call)
		if err != nil {
			return nil, err
		}
		need = asks
	}
	if !need {
		return nil, nil
	}
	// An invalid request is returned to the agent at once, so the owner is
	// only asked about calls that can run.
	if err := c.check(call); err != nil {
		return nil, err
	}
	summary := summarize(a.Name, raw)
	var p *project.Project
	if ref := str(call.Args, "project"); ref != "" {
		pr, entry, err := c.Workspace.Project(ref)
		if err != nil {
			return nil, err
		}
		p = pr
		if risk == op.Code && a.Effect != Destructive && !a.Owner && (entry.AgentCode || call.Access != nil && call.Access.CodeUnasked(p.ID)) {
			return nil, nil
		}
		// A name or path could lead elsewhere by the time it is approved.
		raw["project"], call.Args["project"] = p.ID, p.ID
	}
	var change []string
	if a.Change != nil {
		lines, err := call.changes()
		if err != nil {
			return nil, err
		}
		change = lines
		raw = call.Args
	}
	args, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	riskName := string(risk)
	if a.Owner {
		riskName = "owner"
	} else if riskName == "" {
		riskName = a.Effect
	}
	ap := workspace.Approval{Actor: call.Actor.String(), ActorID: call.Actor.ID, Kind: call.Actor.Kind, Via: call.Actor.Via, Action: a.Name,
		Args: args, Summary: summary, Risk: riskName, Owner: a.Owner}
	if p != nil {
		ap.Project = p.ID
		if ap.Inputs, ap.Preview, ap.Request, err = c.review(p, call); err != nil {
			return nil, err
		}
	}
	if change != nil {
		ap.Change, ap.Request = change, changePrint(change)
	}
	filed, err := c.Workspace.AddApproval(ap)
	if err != nil {
		return nil, err
	}
	c.Workspace.Record(workspace.Activity{Actor: call.Actor.String(), Action: a.Name, Project: ap.Project, Summary: "waiting for approval: " + ap.Summary})
	c.publishApproval(*filed)
	why := "This needs the owner's approval."
	if a.Owner {
		why = "Only the owner decides this, so Crimson asked them."
	}
	return &Pending{Approval: filed.ID, Status: workspace.Pending,
		Message: why + " They can approve it in Crimson (Approvals) from any paired device; poll the approval action with this id, or take it back with approval_withdraw."}, nil
}

// Decide approves or denies a pending request. Only a person may call it.
func (c *Core) Decide(ctx context.Context, actor jobs.Actor, id string, approve bool) (workspace.Approval, error) {
	if !actor.IsPerson() {
		return workspace.Approval{}, Errorf("forbidden", "only the owner decides approvals")
	}
	status := workspace.Denied
	if approve {
		status = workspace.Approved
	}
	ap, err := c.Workspace.Decide(id, status)
	if err != nil {
		return ap, &Error{Code: "conflict", Msg: err.Error()}
	}
	c.Workspace.Record(workspace.Activity{Actor: actor.String(), Action: "decide_approval", Project: ap.Project, Summary: status + " " + ap.Actor + ": " + ap.Summary})
	if approve {
		by := jobs.Actor{Kind: ap.Kind, ID: ap.ActorID, Via: ap.Via}
		out, err := c.dispatch(ctx, by, ap.Action, ap.Args, how{approved: true, reviewed: &ap})
		var raw []byte
		run, errText, secret := "", "", ""
		if t, ok := out.(*NewToken); ok {
			// The token goes to the owner who approves, in this answer alone.
			secret = t.Token
			out = map[string]any{"agent": t.Agent, "note": "the owner was shown the token and passes it on"}
		}
		if err != nil {
			errText = err.Error()
		} else {
			run = runOf(out)
			if r, ok := out.(*jobs.Record); ok {
				raw, _ = json.Marshal(r.Summary())
			} else {
				raw, _ = json.Marshal(out)
				if len(raw) > 64<<10 {
					raw = []byte(`{"note":"result too large to keep; run the read action again"}`)
				}
			}
		}
		c.Workspace.Outcome(id, run, raw, errText)
		ap, _ = c.Workspace.Approval(id)
		c.publishApproval(ap)
		ap.Secret = secret
		return ap, nil
	}
	c.publishApproval(ap)
	return ap, nil
}

func (c *Core) publishApproval(ap workspace.Approval) {
	ap.Secret = ""
	c.Hub.Publish(events.Event{Type: "approval", Project: ap.Project, Data: ap})
}

// runOf is the id of the run a result describes, if it describes one.
func runOf(out any) string {
	switch r := out.(type) {
	case *jobs.Record:
		return r.ID
	case *RunBrief:
		return r.runID()
	}
	return ""
}

// projectID turns a project reference into its id when it names one.
func (c *Core) projectID(ref string) string {
	if ref == "" {
		return ""
	}
	if p, _, err := c.Workspace.Project(ref); err == nil {
		return p.ID
	}
	return ref
}

// summarize describes a call for the activity log without file contents.
func summarize(name string, args map[string]any) string {
	var parts []string
	for _, k := range []string{"agent", "name", "study", "operation", "path", "run", "version", "language", "title"} {
		if v := str(args, k); v != "" {
			if k == "operation" && str(args, "study") != "" {
				continue
			}
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return name
	}
	return name + " " + strings.Join(parts, " ")
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}
