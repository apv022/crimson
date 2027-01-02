// Package solapp runs Crimson as a Sol app: the manifest is generated from
// the action registry, Sol's verified caller headers decide who is asking,
// and Sol's action endpoint dispatches into the same command model as the
// CLI and the web UI.
package solapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/sol/sdk/go/sol"
)

// ID is the Sol app id.
const ID = "crimson"

// solSchema reduces an input schema to the subset Sol understands: type,
// required, properties, items and enum. Values Sol cannot describe, such as a
// number or a string with a unit, are left unconstrained; Crimson checks them
// itself. What is lost is said in the action's description (describe).
func solSchema(s *schema.Schema) *sol.Schema { return reduce(s, 0) }

func reduce(s *schema.Schema, depth int) *sol.Schema {
	if s == nil {
		return nil
	}
	out := &sol.Schema{}
	switch s.Type {
	case schema.Object, schema.Array, schema.String, schema.Number, schema.Integer, schema.Boolean:
		out.Type = s.Type
	}
	if s.See != "" {
		return out
	}
	// Sol refuses a wrong choice without saying which there are, and its help
	// shows only those of the top level. Deeper ones are in the description,
	// and Crimson refuses them in full.
	for _, e := range s.Enum {
		if depth > 1 {
			break
		}
		if b, err := json.Marshal(e); err == nil {
			out.Enum = append(out.Enum, b)
		}
	}
	if s.Type == schema.Object {
		// Sol would refuse an empty group that Crimson takes as left out.
		if !s.Opt {
			out.Required = s.Required
		}
		for name, p := range s.Properties {
			if out.Properties == nil {
				out.Properties = map[string]*sol.Schema{}
			}
			out.Properties[name] = reduce(p, depth+1)
		}
	}
	if s.Items != nil {
		out.Items = reduce(s.Items, depth+1)
	}
	return out
}

// describe is an action's description in Sol. Sol shows the names and types of
// the top level only, so what is inside a group, its choices and the unit of a
// quantity are written out here, in short. * marks what is required.
func describe(a *actions.Action) string {
	text := a.Description()
	if a.Owner {
		text += " The owner is always asked first, in Crimson."
	}
	nested := false
	for _, name := range a.Params.Names() {
		p := a.Params.Properties[name]
		group, list := p, ""
		if p.Type == schema.Array && p.Items != nil {
			group, list = p.Items, "[]"
		}
		switch {
		case p.See != "":
			nested = true
		case p.Type == schema.Quantity:
			text += fmt.Sprintf(" %s: a number in %s or text with a unit.", name, p.Unit)
		case group.Type == schema.Object && len(group.Properties) > 0:
			nested = true
			var parts []string
			for _, k := range group.Names() {
				f := group.Properties[k]
				if f.Advanced {
					continue
				}
				if slices.Contains(group.Required, k) {
					k += "*"
				}
				if len(f.Enum) > 1 {
					k += " " + strings.Join(f.Enum, "|")
				}
				parts = append(parts, k)
			}
			text += fmt.Sprintf(" %s%s: {%s}.", name, list, strings.Join(parts, ", "))
			for _, k := range group.Names() {
				text += choices(k, group.Properties[k])
			}
		}
	}
	if nested {
		text += " Exact types: crimson.actions with name " + a.Name + "."
	}
	return text
}

// choices lists the enumerations inside a group of a group.
func choices(path string, s *schema.Schema) string {
	text := ""
	if s.See != "" {
		return ""
	}
	if s.Items != nil {
		s = s.Items
	}
	for _, k := range s.Names() {
		p := s.Properties[k]
		if len(p.Enum) > 1 {
			text += fmt.Sprintf(" %s.%s: %s.", path, k, strings.Join(p.Enum, "|"))
		}
		text += choices(path+"."+k, p)
	}
	return text
}

// about is the first thing an agent reads in Sol; Raygent shows its first 140
// characters.
const about = "Engineering workbench: simulations, solvers, reproducible runs. Agents: start with crimson.skills, or crimson.capabilities with a query. " +
	"crimson.capability gives an operation's input schema, crimson.run runs it. Pass nested values in one --args JSON object, and --json."

// Manifest is app.json for this build.
func Manifest(version string) *sol.Manifest {
	m := &sol.Manifest{
		ID: ID, Name: "Crimson", Version: version, Exec: "crimson", UI: "/", Icon: "icon.svg", PairedUI: true,
		Description: about,
		Scopes:      []string{}, RunsOn: []string{"any"},
	}
	for _, a := range actions.All() {
		if a.PersonOnly || a.Hidden {
			continue
		}
		effect := a.Effect
		// What only the owner decides is asked in Crimson for everybody who comes
		// this way, with what would change. Sol asking too would be the same
		// question twice, the first time without the answer in view.
		approval := sol.ApprovalNever
		if a.Effect == actions.Destructive && !a.Owner {
			approval = sol.ApprovalAgents
		}
		m.Actions = append(m.Actions, sol.ActionSpec{Name: ID + "." + a.Name, Description: describe(a), Input: solSchema(a.Params), Effect: effect, Approval: approval})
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
		if body, err = short(a, body); err != nil {
			sol.WriteError(w, sol.Errorf("bad_request", err.Error()))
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
		// so code still goes through Crimson's own queue, and so does what only the
		// owner decides, even for the owner: a shell of theirs may be an agent's.
		var out any
		if sol.CallerOf(r).Requested.IsZero() || a.Effect != actions.Destructive || a.Owner {
			out, err = core.DispatchAsking(r.Context(), actor, name, body)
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

// short makes the short answer the default: sol do is how agents reach
// Crimson, also in a shell of the owner's where Sol knows no agent. The owner's
// pages do not come through here.
func short(a *actions.Action, body []byte) ([]byte, error) {
	if a.Params.Properties["full"] == nil {
		return body, nil
	}
	args := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &args); err != nil {
			return nil, errors.New("arguments are not a JSON object")
		}
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	if v, ok := args["full"]; !ok || string(v) == "null" {
		args["full"] = json.RawMessage("false")
	}
	return json.Marshal(args)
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
	if a.Owner {
		out["asksOwner"] = "always"
	}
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
