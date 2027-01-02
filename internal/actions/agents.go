package actions

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
)

// agentInfo is an agent in the list, with its projects by name.
type agentInfo struct {
	Agent string `json:"agent"`
	Kind  string `json:"kind"`
	Name  string `json:"name,omitempty"`
	Level string `json:"level"`
	// AllProjects, or only those listed.
	AllProjects bool              `json:"allProjects"`
	Projects    []agentProject    `json:"projects,omitempty"`
	MaxJobs     int               `json:"maxJobs,omitempty"`
	MaxTime     float64           `json:"maxTimeSeconds,omitempty"`
	Tokens      []workspace.Token `json:"tokens,omitempty"`
	Seen        time.Time         `json:"seen,omitzero"`
	Waiting     int               `json:"waiting,omitempty"` // its requests
	Default     bool              `json:"default,omitempty"` // the owner set nothing
}

type agentProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (c *Core) agentInfo(l workspace.Listed, pending []workspace.Approval) agentInfo {
	out := agentInfo{Agent: l.ID, Kind: l.Kind, Name: l.Name, Level: l.Level, AllProjects: !l.Limited, MaxJobs: l.MaxJobs, MaxTime: l.MaxTime, Tokens: l.Tokens, Seen: l.Seen, Default: !l.Custom()}
	all := c.Workspace.Projects()
	for _, id := range l.Projects {
		p := agentProject{ID: id, Name: id}
		if i := slices.IndexFunc(all, func(e workspace.Entry) bool { return e.ID == id }); i >= 0 {
			p.Name = all[i].Name
		}
		out.Projects = append(out.Projects, p)
	}
	for _, a := range pending {
		if a.Kind == l.Kind && a.ActorID == l.ID {
			out.Waiting++
		}
	}
	return out
}

// levelWords explain the levels to the owner and to agents.
var levelWords = map[string]string{
	workspace.LevelRead: "read projects, runs and files",
	workspace.LevelEdit: "also change files, studies and reports",
	workspace.LevelRun:  "also run safe operations, and ask before running code",
	workspace.LevelCode: "also run code without asking in the listed projects",
}

// wantedAgent is the agent that agent_set describes, before and after. Projects
// that the caller may not see are named as the caller wrote them, for the owner
// alone to read.
func wantedAgent(c *Call) (was, now workspace.Agent, err error) {
	kind, id := str(c.Args, "kind"), str(c.Args, "agent")
	was = c.Core.Workspace.Agent(kind, id)
	now = was
	now.Projects = slices.Clone(was.Projects)
	if reset, _ := c.Args["reset"].(bool); reset {
		now = workspace.Agent{Kind: kind, ID: id, Level: workspace.LevelRun}
	}
	if v := str(c.Args, "level"); v != "" {
		now.Level = v
	}
	if v, ok := c.Args["name"].(string); ok {
		now.Name = strings.TrimSpace(v)
	}
	if list, ok := c.Args["projects"].([]any); ok {
		now.Limited, now.Projects = true, nil
		for i, v := range list {
			ref, _ := v.(string)
			if ref == "*" {
				if len(list) > 1 {
					return was, now, Errorf("bad_request", "projects: * means all of them and stands alone")
				}
				now.Limited = false
				break
			}
			if p, _, err := c.Core.Workspace.Project(ref); err == nil {
				ref = p.ID
				list[i] = ref // definite, in the request that is filed
			} else if c.Actor.IsPerson() && c.Reviewed == nil && !slices.Contains(was.Projects, ref) {
				return was, now, Errorf("not_found", "projects: %v", err)
			}
			if !slices.Contains(now.Projects, ref) {
				now.Projects = append(now.Projects, ref)
			}
		}
	}
	if v, ok := c.Args["max_jobs"].(float64); ok {
		now.MaxJobs = int(v)
	}
	if v, ok := c.Args["max_time"].(float64); ok {
		now.MaxTime = v
	}
	if err := now.Check(); err != nil {
		return was, now, Errorf("bad_request", "%v", err)
	}
	return was, now, nil
}

func who(kind, id, name string) string {
	s := kind + " " + id
	if name != "" {
		s += " (" + name + ")"
	}
	return s
}

func orNone(n float64, unit string) string {
	if n == 0 {
		return "none"
	}
	return strings.TrimSpace(num(n) + " " + unit)
}

func (c *Core) projectsOf(a workspace.Agent) string {
	switch {
	case !a.Limited:
		return "all"
	case len(a.Projects) == 0:
		return "none"
	}
	return strings.Join(names(c, a.Projects), ", ")
}

func agentChange(c *Call) ([]string, error) {
	was, now, err := wantedAgent(c)
	if err != nil {
		return nil, err
	}
	lines := []string{"For " + who(now.Kind, now.ID, now.Name) + ":"}
	add := func(what, a, b string) {
		if a != b {
			lines = append(lines, fmt.Sprintf("%s: %s → %s", what, a, b))
		}
	}
	add("name", was.Name, now.Name)
	add("level", was.Level+" ("+levelWords[was.Level]+")", now.Level+" ("+levelWords[now.Level]+")")
	add("projects", c.Core.projectsOf(was), c.Core.projectsOf(now))
	add("most jobs at once", orNone(float64(was.MaxJobs), ""), orNone(float64(now.MaxJobs), ""))
	add("longest run", orNone(was.MaxTime, "s"), orNone(now.MaxTime, "s"))
	// Of another agent, an agent learns nothing, not even that.
	if len(lines) == 1 {
		if c.Access != nil && (now.Kind != c.Actor.Kind || now.ID != c.Actor.ID) {
			return append(lines, "nothing: it is set like this already"), nil
		}
		return nil, Errorf("bad_request", "nothing would change for %s", who(now.Kind, now.ID, now.Name))
	}
	return lines, nil
}

// NewToken is the answer that holds a new secret, once.
type NewToken struct {
	Agent string `json:"agent"`
	Token string `json:"token"`
	Note  string `json:"note"`
}

func init() {
	kind := schema.F("kind", schema.Pick("Kind", "agent", "app").With("agent").Doc("app for another Sol app"))
	agentID := schema.R("agent", schema.Str("Agent").Doc("Its id, as agents lists it: the name of a token, or the id of a Sol agent or app"))

	register(&Action{Name: "agents", Quiet: true,
		Summary: "What agents and other apps may do here: level, projects and limits. An agent sees only itself.",
		Returns: "{agents: [{agent, kind, level, allProjects, projects, maxJobs, maxTimeSeconds}], levels}",
		Run: func(c *Call) (any, error) {
			pending := c.Core.Workspace.Approvals(workspace.Pending)
			out := []agentInfo{}
			for _, l := range c.Core.Workspace.AgentList() {
				if c.Access == nil || l.Kind == c.Actor.Kind && l.ID == c.Actor.ID {
					out = append(out, c.Core.agentInfo(l, pending))
				}
			}
			return map[string]any{"agents": out, "levels": levelWords}, nil
		}})

	register(&Action{Name: "agent_set", Effect: Write, Owner: true, Change: agentChange,
		Summary: "Set what an agent or app may do. Left out means unchanged.",
		Returns: "the agent as agents lists it",
		Params: schema.Obj(agentID, kind,
			schema.F("level", schema.OneOf("Level", workspace.Levels...).Doc("read; edit files; run safe operations; code also runs code unasked in the listed projects")),
			schema.F("projects", schema.ArrayOf("Projects", schema.Str("Project")).Doc("The only ones it may see; [\"*\"] for all")),
			schema.F("max_jobs", schema.Int("Jobs at once").Range(0, 1000).Doc("Queued or running, a sweep being one; 0 for no limit")),
			schema.F("max_time", schema.Qty("Longest run", "s").Range(0, 7*86400).Doc("0 for no limit")),
			schema.F("name", schema.Str("Name").Doc("Your own name for it")),
			schema.F("reset", schema.Bool("Start from the default: run, all projects, no limits"))),
		Run: func(c *Call) (any, error) {
			_, now, err := wantedAgent(c)
			if err != nil {
				return nil, err
			}
			all := c.Core.Workspace.Projects()
			for _, id := range now.Projects {
				if !slices.ContainsFunc(all, func(e workspace.Entry) bool { return e.ID == id }) && !slices.Contains(c.Core.Workspace.Agent(now.Kind, now.ID).Projects, id) {
					return nil, Errorf("not_found", "projects: there is no project %q", id)
				}
			}
			if err := c.Core.Workspace.SetAgent(now); err != nil {
				return nil, err
			}
			return c.Core.agentInfo(workspace.Listed{Agent: now}, nil), nil
		}})

	register(&Action{Name: "agent_token", Effect: Write, Owner: true,
		Summary: "Make a token that signs an agent in over HTTP or the command line, in place of the one it had. Sol agents need none.",
		Returns: "{agent, token}, to the owner alone and once",
		Params:  schema.Obj(schema.R("agent", schema.Str("Agent").Doc("A name of lower-case letters, digits, - and _"))),
		Change: func(c *Call) ([]string, error) {
			id := str(c.Args, "agent")
			if err := workspace.CheckAgentName(id); err != nil {
				return nil, Errorf("bad_request", "agent: %v", err)
			}
			a := c.Core.Workspace.Agent("agent", id)
			first := "Make a token for agent " + id
			for _, l := range c.Core.Workspace.AgentList() {
				if l.Kind == "agent" && l.ID == id && slices.ContainsFunc(l.Tokens, func(t workspace.Token) bool { return !t.Session }) {
					first = "Make a new token for agent " + id + "; the one it has stops working"
				}
			}
			return []string{first, "Whoever holds it has the level " + a.Level + " (" + levelWords[a.Level] + "), projects: " + c.Core.projectsOf(a)}, nil
		},
		Run: func(c *Call) (any, error) {
			id := str(c.Args, "agent")
			secret, err := c.Core.Workspace.NewToken(id)
			if err != nil {
				return nil, Errorf("bad_request", "agent: %v", err)
			}
			return &NewToken{Agent: id, Token: secret, Note: "Shown once. Give it to the agent as CRIMSON_TOKEN. A running server picks it up."}, nil
		}})

	register(&Action{Name: "agent_revoke", Effect: Destructive, Owner: true,
		Summary: "Revoke an agent's tokens at once and drop its waiting requests. What it may do stays set. A Sol agent is revoked in Sol.",
		Returns: "{revoked, requests}",
		Params:  schema.Obj(schema.R("agent", schema.Str("Agent"))),
		Change: func(c *Call) ([]string, error) {
			return []string{"Revoke the token of agent " + str(c.Args, "agent") + ". It is signed out at once and its waiting requests are dropped."}, nil
		},
		Run: func(c *Call) (any, error) {
			id := str(c.Args, "agent")
			if err := c.Core.Workspace.RevokeToken(id); err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			n, err := c.Core.withdraw(func(a *workspace.Approval) bool { return a.Kind == "agent" && a.ActorID == id })
			return map[string]any{"revoked": id, "requests": n}, err
		}})

	register(&Action{Name: "approval_withdraw", Effect: Write, Level: workspace.LevelRead,
		Summary: "Take back a request of your own that still waits for the owner.",
		Returns: "{withdrawn}", Params: schema.Obj(schema.R("id", schema.Str("Approval id"))),
		Run: func(c *Call) (any, error) {
			id := str(c.Args, "id")
			n, err := c.Core.withdraw(func(a *workspace.Approval) bool {
				return a.ID == id && a.Kind == c.Actor.Kind && a.ActorID == c.Actor.ID
			})
			if err == nil && n == 0 {
				err = Errorf("not_found", "you have no waiting request %q", id)
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{"withdrawn": id}, nil
		}})
}

// withdraw ends waiting requests and tells who is watching.
func (c *Core) withdraw(which func(*workspace.Approval) bool) (int, error) {
	list, err := c.Workspace.Withdraw(which)
	for _, a := range list {
		c.publishApproval(a)
	}
	return len(list), err
}
