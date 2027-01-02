package actions

// What an agent may do, as the owner set it, and who sees what. Everything an
// agent calls passes admit; the HTTP endpoints that are not actions use
// ProjectFor and EventFor.

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/workspace"
)

func changePrint(lines []string) string {
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// access returns what the owner set for a caller; nil for the owner.
func (c *Core) access(actor jobs.Actor) *workspace.Agent {
	if actor.IsPerson() {
		return nil
	}
	a := c.Workspace.Agent(actor.Kind, actor.ID)
	return &a
}

// among picks the projects a caller may know about. A folder with Crimson's own
// state in it, opened by an earlier version, is the owner's alone.
func (c *Core) among(a *workspace.Agent) func(workspace.Entry) bool {
	if a == nil {
		return nil
	}
	return func(e workspace.Entry) bool { return a.Sees(e.ID) && !c.Workspace.HoldsState(e.Path) }
}

// ProjectFor opens a project for a caller. One that the caller may not see is
// not found, as if it did not exist.
func (c *Core) ProjectFor(actor jobs.Actor, ref string) (*project.Project, error) {
	p, _, err := c.Workspace.ProjectAmong(ref, c.among(c.access(actor)))
	if err != nil {
		return nil, Errorf("not_found", "%v", err)
	}
	return p, nil
}

// admit applies the owner's settings for an agent to a call. From here on the
// project argument is an id, which cannot come to mean another project.
func (c *Core) admit(call *Call, raw map[string]any) error {
	a := call.Action
	c.Workspace.SeeAgent(call.Actor.Kind, call.Actor.ID)
	call.Access = c.access(call.Actor)
	if !a.Owner && !workspace.Allows(call.Access.Level, a.Level) {
		return Errorf("forbidden", "%s needs the level %s, and the owner gave you %s; agents shows your limits, agent_set asks the owner for other ones", a.Name, a.Level, call.Access.Level)
	}
	if ref := str(call.Args, "project"); ref != "" {
		p, _, err := c.Workspace.ProjectAmong(ref, c.among(call.Access))
		if err != nil {
			return Errorf("not_found", "%v", err)
		}
		call.Args["project"], raw["project"] = p.ID, p.ID
	}
	return nil
}

// sees reports whether the caller may know of something in a project, or of
// something outside any project.
func (c *Call) sees(id string) bool {
	return c.Access == nil || c.Core.seesProject(c.Access, id)
}

func (c *Core) seesProject(a *workspace.Agent, id string) bool {
	if !a.Limited {
		return true
	}
	return id != "" && a.Sees(id)
}

// approvalFor is a request as a caller may see it: agents see their own and
// those in their projects, but of the owner's decisions only their own, without
// what it says about the owner's computer.
func (c *Core) approvalFor(actor jobs.Actor, a *workspace.Agent, ap workspace.Approval) (workspace.Approval, bool) {
	if a == nil {
		return ap, true
	}
	own := ap.Kind == actor.Kind && ap.ActorID == actor.ID
	if ap.Owner {
		ap.Args, ap.Preview, ap.Change, ap.Request, ap.Project = nil, nil, nil, "", ""
		return ap, own
	}
	return ap, own || c.seesProject(a, ap.Project)
}

// EventFor is an event as a caller may see it.
func (c *Core) EventFor(actor jobs.Actor, e events.Event) (events.Event, bool) {
	a := c.access(actor)
	if a == nil || e.Type == "reset" {
		return e, true
	}
	switch d := e.Data.(type) {
	case *workspace.Approval:
		ap, ok := c.approvalFor(actor, a, *d)
		e.Data = ap
		if ap.Owner {
			e.Project = ""
		}
		return e, ok
	case workspace.Approval:
		ap, ok := c.approvalFor(actor, a, d)
		e.Data = ap
		if ap.Owner {
			e.Project = ""
		}
		return e, ok
	case workspace.Activity:
		return e, c.seesActivity(actor, a, d)
	}
	return e, c.seesProject(a, e.Project)
}

func (c *Core) seesActivity(actor jobs.Actor, a *workspace.Agent, x workspace.Activity) bool {
	return a == nil || x.Actor == actor.String() || c.seesProject(a, x.Project)
}

// limit applies an agent's own time limit to a run.
func (a *Call) limit(req *jobs.Request) error {
	if a.Access == nil || a.Access.MaxTime <= 0 {
		return nil
	}
	most := time.Duration(a.Access.MaxTime * float64(time.Second))
	if t, ok := a.Args["timeout"].(float64); ok && t > a.Access.MaxTime {
		return Errorf("bad_request", "timeout: the owner limits your runs to %s each", most)
	}
	t := req.Timeout
	if t <= 0 {
		if o, ok := op.Get(req.Operation); ok {
			t = o.Spec().Timeout
		}
	}
	if t <= 0 {
		t = jobs.DefaultTimeout
	}
	req.Timeout = min(t, most)
	return nil
}

// room refuses a job over the agent's own limit. What the owner approved one by
// one is not counted against it.
func (c *Call) room() error {
	if c.Access == nil || c.Access.MaxJobs <= 0 || c.Approved {
		return nil
	}
	n := 0
	for _, r := range c.Core.Jobs.ActiveRuns() {
		if s, ok := r["run"].(jobs.Summary); ok && s.Parent == "" && s.Actor.Kind == c.Actor.Kind && s.Actor.ID == c.Actor.ID {
			n++
		}
	}
	if n >= c.Access.MaxJobs {
		return Errorf("conflict", "you have %d jobs queued or running, which is the owner's limit for you; wait for one or cancel it", n)
	}
	return nil
}

// keep saves what an agent is about to overwrite or delete, so that the owner
// can have it back. It fails rather than lose something.
func (c *Call) keep(p *project.Project, paths ...string) error {
	if c.Access == nil {
		return nil
	}
	return c.keepAlways(p, paths...)
}

func (c *Call) keepAlways(p *project.Project, paths ...string) error {
	for _, path := range paths {
		f, st, err := openFile(p.Root, path)
		if err != nil {
			continue // new, a folder, or refused by the write itself
		}
		f.Close()
		if st.Size() > workspace.MaxVersionBytes {
			return Errorf("conflict", "%s is larger than %d MB, so Crimson cannot keep a copy of it; replacing or deleting it is the owner's to do", path, workspace.MaxVersionBytes>>20)
		}
		b, err := p.ReadBytes(path, workspace.MaxVersionBytes)
		if err == nil {
			err = c.Core.Workspace.KeepVersion(p.ID, workspace.Version{Path: path, By: c.Actor.String(), Action: c.Action.Name}, b)
		}
		if err != nil {
			return Errorf("conflict", "could not keep the earlier version of %s, so nothing was changed: %v", path, err)
		}
	}
	return nil
}

// wrote remembers the files an agent wrote, to tell its versions from the
// owner's.
func (c *Call) wrote(p *project.Project, paths ...string) {
	if c.Access == nil {
		return
	}
	for _, path := range paths {
		sum := ""
		if b, err := p.ReadBytes(path, workspace.MaxVersionBytes); err == nil {
			sum = sha(b)
		}
		_ = c.Core.Workspace.AgentWrote(p.ID, path, sum)
	}
}

// asks says whether a call of the action waits for the owner.
func (a *Action) asks() string {
	switch {
	case a.PersonOnly:
		return "refused"
	case a.Owner || a.Effect == Destructive:
		return "always"
	case a.Risk != nil || a.Asks != nil:
		return "sometimes"
	}
	return ""
}

func names(c *Core, ids []string) []string {
	out := []string{}
	all := c.Workspace.Projects()
	for _, id := range ids {
		if i := slices.IndexFunc(all, func(e workspace.Entry) bool { return e.ID == id }); i >= 0 {
			out = append(out, all[i].Name+" ("+all[i].Path+")")
		} else {
			out = append(out, id+" (not in the list of projects)")
		}
	}
	return out
}

var submitting sync.Mutex

// submit starts a job within the agent's own limit, one call at a time so that
// two calls do not both find the last place.
func (c *Call) submit(req jobs.Request) (*jobs.Record, error) {
	if c.Access != nil && c.Access.MaxJobs > 0 {
		submitting.Lock()
		defer submitting.Unlock()
		if err := c.room(); err != nil {
			return nil, err
		}
	}
	return c.Core.Jobs.Submit(req)
}

// ownersRun reports whether the run that a call names was started by the owner.
func ownersRun(c *Call) (bool, error) {
	p, err := openArg(c)
	if err != nil {
		return false, err
	}
	r, err := c.Core.Jobs.Get(p, str(c.Args, "run"))
	if err != nil {
		return false, Errorf("not_found", "%v", err)
	}
	return r.Actor.IsPerson() && !jobs.Terminal(r.Status), nil
}

// runChange describes the run that a call stops or deletes.
func runChange(verb string) func(*Call) ([]string, error) {
	return func(c *Call) ([]string, error) {
		p, err := openArg(c)
		if err != nil {
			return nil, err
		}
		r, err := c.Core.Jobs.Get(p, str(c.Args, "run"))
		if err != nil {
			return nil, Errorf("not_found", "%v", err)
		}
		lines := []string{verb + " the run " + r.Title + " (" + r.ID + ")", "Operation " + r.Operation + ", started by " + r.Actor.String() + " on " + r.Created.UTC().Format("2 January 2006, 15:04 UTC")}
		if r.Kind != "" {
			lines = append(lines, map[bool]string{true: "The runs it is made of stop too", false: "The runs it is made of stay"}[verb == "Stop"])
		}
		return lines, nil
	}
}

// planAnswer is a plan with what the owner should look at before running it.
type planAnswer struct {
	*jobs.Plan
	// AgentWrote are the files, of those that decide what code runs, that an
	// agent was the last to write.
	AgentWrote []string `json:"agentWrote,omitempty"`
}

// unread lists the study and input files of a run of code whose present content
// comes from an agent: the owner who starts the run approves them unseen.
func (c *Core) unread(p *project.Project, req *jobs.Request, plan *jobs.Plan) []string {
	risky := false
	for _, id := range append([]string{req.Operation}, stageOperations(req)...) {
		o, ok := op.Get(id)
		risky = risky || ok && o.Spec().Risk != op.Safe
	}
	if !risky {
		return nil
	}
	written := c.Workspace.WrittenByAgents(p.ID)
	var out []string
	if rel, err := study.PathFor(req.Study); req.Study != "" && err == nil && written[rel] != "" {
		if b, err := p.ReadBytes(rel, 1<<20); err == nil && sha(b) == written[rel] {
			out = append(out, rel)
		}
	}
	for path, sum := range plan.Inputs {
		if written[path] == sum {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// changes is the action's Change with every line on one line: a file, project or
// agent name must not be able to add a line of its own, or reverse the text.
func (c *Call) changes() ([]string, error) {
	lines, err := c.Action.Change(c)
	for i, l := range lines {
		lines[i] = strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return '\uFFFD'
			}
			return r
		}, l)
	}
	return lines, err
}
