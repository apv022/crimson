package workspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Levels of what an agent may do, each including the ones before it.
const (
	LevelRead = "read" // look at projects, runs and files
	LevelEdit = "edit" // and change files, studies and reports
	LevelRun  = "run"  // and run safe operations, and ask for code; the default
	LevelCode = "code" // and run code unasked in the projects listed for it
)

// Levels in order.
var Levels = []string{LevelRead, LevelEdit, LevelRun, LevelCode}

// Allows reports whether a level includes another.
func Allows(have, need string) bool {
	return slices.Index(Levels, have) >= max(0, slices.Index(Levels, need))
}

// Agent is a caller other than the owner, a token agent, a Sol agent or
// another Sol app, and what the owner lets it do. It is keyed by the identity
// that the token or Sol verified.
type Agent struct {
	Kind string `json:"kind"` // agent or app
	ID   string `json:"id"`
	Name string `json:"name,omitempty"` // the owner's own name for it
	// Level is one of Levels.
	Level string `json:"level,omitempty"`
	// Limited agents see only Projects; the list may be empty.
	Limited  bool     `json:"limited,omitempty"`
	Projects []string `json:"projects,omitempty"` // ids
	// MaxJobs limits the jobs it has queued or running, MaxTime the seconds of
	// one run. 0 is no limit of its own.
	MaxJobs int       `json:"maxJobs,omitempty"`
	MaxTime float64   `json:"maxTime,omitempty"`
	Seen    time.Time `json:"seen,omitzero"`
}

// Sees reports whether the agent may know about a project.
func (a *Agent) Sees(project string) bool { return !a.Limited || slices.Contains(a.Projects, project) }

// CodeUnasked reports whether it may run code in a project without asking.
func (a *Agent) CodeUnasked(project string) bool {
	return a.Level == LevelCode && a.Limited && slices.Contains(a.Projects, project)
}

// Custom reports whether the owner set something for this agent.
func (a *Agent) Custom() bool {
	return a.Level != LevelRun || a.Limited || a.MaxJobs > 0 || a.MaxTime > 0 || a.Name != ""
}

// Check refuses settings that say nothing or too much.
func (a *Agent) Check() error {
	switch {
	case a.Kind != "agent" && a.Kind != "app":
		return errors.New("kind is agent or app")
	case a.ID == "" || len(a.ID) > 128 || strings.ContainsAny(a.ID, " \t\r\n"):
		return errors.New("give the agent's id, as the agents action shows it")
	case len(a.Name) > 60:
		return errors.New("the name has at most 60 characters")
	case !slices.Contains(Levels, a.Level):
		return fmt.Errorf("the level is one of %s", strings.Join(Levels, ", "))
	case a.Level == LevelCode && (!a.Limited || len(a.Projects) == 0):
		return errors.New("the level code needs a list of projects, since it lets the agent run code in them without asking")
	case a.MaxJobs < 0 || a.MaxTime < 0:
		return errors.New("a limit cannot be negative")
	}
	return nil
}

// Agent returns what the owner set for a caller, or the default.
func (w *Workspace) Agent(kind, id string) Agent {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.load()
	return w.agentLocked(kind, id)
}

func (w *Workspace) agentLocked(kind, id string) Agent {
	for _, a := range w.state.Agents {
		if a.Kind == kind && a.ID == id {
			if a.Level == "" {
				a.Level = LevelRun
			}
			a.Projects = slices.Clone(a.Projects)
			return a
		}
	}
	return Agent{Kind: kind, ID: id, Level: LevelRun}
}

// SetAgent saves what an agent may do.
func (w *Workspace) SetAgent(a Agent) error {
	if err := a.Check(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.change(func() error {
		if i := w.agentIndex(a.Kind, a.ID); i >= 0 {
			a.Seen = w.state.Agents[i].Seen
			w.state.Agents[i] = a
		} else {
			w.state.Agents = append(w.state.Agents, a)
		}
		return nil
	})
}

func (w *Workspace) agentIndex(kind, id string) int {
	return slices.IndexFunc(w.state.Agents, func(a Agent) bool { return a.Kind == kind && a.ID == id })
}

const (
	maxAgents = 500
	seenEvery = 10 * time.Minute
)

// SeeAgent remembers that an agent called, so that the owner can find it in
// the list.
func (w *Workspace) SeeAgent(kind, id string) {
	if id == "" || len(id) > 128 {
		return
	}
	now := time.Now().UTC()
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.seen[kind+" "+id]) < seenEvery {
		return
	}
	if w.seen == nil {
		w.seen = map[string]time.Time{}
	}
	w.seen[kind+" "+id] = now
	_ = w.change(func() error {
		i := w.agentIndex(kind, id)
		if i < 0 {
			if len(w.state.Agents) >= maxAgents {
				return errUnchanged
			}
			w.state.Agents = append(w.state.Agents, Agent{Kind: kind, ID: id, Level: LevelRun})
			i = len(w.state.Agents) - 1
		}
		if now.Sub(w.state.Agents[i].Seen) < seenEvery {
			return errUnchanged
		}
		w.state.Agents[i].Seen = now
		return nil
	})
}

// Token describes an agent's token, never the secret.
type Token struct {
	Created time.Time `json:"created"`
	// Session tokens end with the process that made them (crimson mcp).
	Session bool `json:"session,omitempty"`
}

// Listed is an agent in the owner's list.
type Listed struct {
	Agent
	Tokens []Token `json:"tokens,omitempty"`
}

// AgentList lists every agent and app that holds a token, was set up by the
// owner or has called.
func (w *Workspace) AgentList() []Listed {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.load()
	out := []Listed{}
	for _, a := range w.state.Agents {
		out = append(out, Listed{Agent: w.agentLocked(a.Kind, a.ID)})
	}
	for _, t := range w.state.Tokens {
		i := slices.IndexFunc(out, func(l Listed) bool { return l.Kind == "agent" && l.ID == t.Agent })
		if i < 0 {
			out = append(out, Listed{Agent: Agent{Kind: "agent", ID: t.Agent, Level: LevelRun}})
			i = len(out) - 1
		}
		out[i].Tokens = append(out[i].Tokens, Token{Created: t.Created, Session: t.PID != 0})
	}
	slices.SortStableFunc(out, func(a, b Listed) int { return strings.Compare(a.Kind+" "+a.ID, b.Kind+" "+b.ID) })
	return out
}
