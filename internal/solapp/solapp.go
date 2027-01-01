// Package solapp runs Crimson as a Sol app: the manifest is generated from
// the action registry, Sol's verified caller headers decide who is asking,
// and Sol's action endpoint dispatches into the same command model as the
// CLI and the web UI.
package solapp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/sol/sdk/go/sol"
)

// ID is the Sol app id.
const ID = "crimson"

// solSchema reduces an input schema to the subset Sol understands. Values
// Sol cannot describe, such as a number or a string with a unit, are left
// unconstrained; Crimson checks them itself.
func solSchema(s *schema.Schema) *sol.Schema {
	if s == nil {
		return nil
	}
	out := &sol.Schema{}
	switch s.Type {
	case schema.Object, schema.Array, schema.String, schema.Number, schema.Integer, schema.Boolean:
		out.Type = s.Type
	}
	for _, e := range s.Enum {
		if b, err := json.Marshal(e); err == nil {
			out.Enum = append(out.Enum, b)
		}
	}
	if s.Type == schema.Object {
		out.Required = s.Required
		for name, p := range s.Properties {
			if out.Properties == nil {
				out.Properties = map[string]*sol.Schema{}
			}
			out.Properties[name] = solSchema(p)
		}
	}
	if s.Items != nil {
		out.Items = solSchema(s.Items)
	}
	return out
}

// Manifest is app.json for this build.
func Manifest(version string) *sol.Manifest {
	m := &sol.Manifest{
		ID: ID, Name: "Crimson", Version: version, Exec: "crimson", UI: "/", Icon: "icon.svg", PairedUI: true,
		Description: "Engineering workbench: solvers, projects and reproducible runs on your own machines.",
		Scopes:      []string{}, RunsOn: []string{"any"},
	}
	for _, a := range actions.All() {
		if a.PersonOnly || a.Hidden {
			continue
		}
		effect := a.Effect
		approval := sol.ApprovalNever
		if a.Effect == actions.Destructive {
			approval = sol.ApprovalAgents
		}
		m.Actions = append(m.Actions, sol.ActionSpec{Name: ID + "." + a.Name, Description: a.Summary, Input: solSchema(a.Params), Effect: effect, Approval: approval})
	}
	return m
}

// ManifestJSON renders app.json.
func ManifestJSON(version string) ([]byte, error) {
	m := Manifest(version)
	if err := m.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	return append(b, '\n'), err
}

// Auth trusts the Sol daemon's headers. The daemon strips any sent by others.
type Auth struct{}

// Handle does nothing: Sol signs callers in.
func (Auth) Handle(http.ResponseWriter, *http.Request) bool { return false }

// Actor maps the Sol caller: only the owner's own devices and agents.
func (Auth) Actor(r *http.Request) (jobs.Actor, error) {
	c := sol.CallerOf(r)
	if !c.Self {
		return jobs.Actor{}, actions.Errorf("forbidden", "Crimson is only for the owner's own devices")
	}
	switch {
	case c.Agent != "":
		return jobs.Actor{Kind: "agent", ID: c.Agent, Via: "sol"}, nil
	case c.App != "" && c.App != ID:
		return jobs.Actor{Kind: "app", ID: c.App, Via: "sol"}, nil
	}
	return jobs.Actor{Kind: "person", ID: "owner", Via: "sol"}, nil
}

func solError(err error) error {
	code := actions.Code(err)
	switch code {
	case "bad_request", "not_found", "forbidden", "conflict", "unavailable":
	default:
		code = "bad_request"
	}
	return sol.Errorf(code, err.Error())
}

// Actions serves POST /_sol/actions/{name}.
func Actions(core *actions.Core) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/_sol/actions/"+ID+".")
		if !ok || r.Method != http.MethodPost {
			sol.WriteError(w, sol.Errorf("not_found", "no such action"))
			return
		}
		a, ok := actions.Get(name)
		if !ok || a.PersonOnly || a.Hidden {
			sol.WriteError(w, sol.Errorf("not_found", "no such action"))
			return
		}
		actor, err := Auth{}.Actor(r)
		if err != nil {
			sol.WriteError(w, solError(err))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 12<<20))
		if err != nil {
			sol.WriteError(w, sol.Errorf("bad_request", "the arguments are too large"))
			return
		}
		if r.Header.Get("Sol-Dry-Run") == "1" {
			out, err := dryRun(core, r, actor, a, body)
			if err != nil {
				sol.WriteError(w, solError(err))
				return
			}
			sol.WriteJSON(w, http.StatusOK, out)
			return
		}
		// The daemon sets Sol-Requested when the owner approved the call in
		// Sol's inbox. That shows the arguments, which is enough to delete
		// something. It cannot show or pin the files that a run would execute,
		// so code still goes through Crimson's own queue.
		var out any
		if sol.CallerOf(r).Requested.IsZero() || a.Effect != actions.Destructive {
			out, err = core.Dispatch(r.Context(), actor, name, body)
		} else {
			out, err = core.DispatchApproved(r.Context(), actor, name, body)
		}
		if err != nil {
			sol.WriteError(w, solError(err))
			return
		}
		sol.WriteJSON(w, http.StatusOK, out)
	})
}

// dryRun describes a call without changing anything.
func dryRun(core *actions.Core, r *http.Request, actor jobs.Actor, a *actions.Action, body []byte) (any, error) {
	args := map[string]any{}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &args); err != nil {
			return nil, errors.New("arguments are not a JSON object")
		}
	}
	out := map[string]any{"would": a.Summary, "effect": a.Effect}
	if a.Name == "run" {
		delete(args, "wait")
		b, _ := json.Marshal(args)
		plan, err := core.Dispatch(r.Context(), actor, "validate", b)
		if err != nil {
			return nil, err
		}
		out["plan"] = plan
	}
	return out, nil
}
