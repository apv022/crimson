package actions

// Crimson's own agent skills (skills/, in the Agent Skills format) travel in
// the binary. An agent reads them through these two actions, wherever it
// reaches Crimson from: the CLI, HTTP, MCP or Sol. crimson skills install
// writes them as folders for agents that keep skills of their own.

import (
	"io/fs"
	"path"
	"strings"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/schema"
)

// Skill is one skill's entry in the list.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Skills lists the built-in skills.
func Skills() ([]Skill, error) {
	entries, err := fs.ReadDir(crimson.Skills(), ".")
	if err != nil {
		return nil, err
	}
	out := []Skill{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		text, err := SkillText(e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, Skill{Name: e.Name(), Description: frontValue(text, "description")})
	}
	return out, nil
}

// SkillText is a skill's SKILL.md.
func SkillText(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return "", Errorf("bad_request", "%q is not a skill name", name)
	}
	b, err := fs.ReadFile(crimson.Skills(), path.Join(name, "SKILL.md"))
	if err != nil {
		all, _ := fs.ReadDir(crimson.Skills(), ".")
		var names []string
		for _, e := range all {
			names = append(names, e.Name())
		}
		return "", Errorf("not_found", "there is no skill %q; there are %s", name, strings.Join(names, ", "))
	}
	return string(b), nil
}

// frontValue reads a one-line value of a skill's front matter.
func frontValue(text, key string) string {
	head, _, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---")
	if !ok {
		return ""
	}
	for _, l := range strings.Split(head, "\n") {
		if v, ok := strings.CutPrefix(l, key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func init() {
	register(&Action{Name: "skills", Summary: "Crimson's own instructions for agents, by area. Read the one that fits with the skill action before you start.",
		Returns: "{skills: [{name, description}], also}", Quiet: true,
		Run: func(c *Call) (any, error) {
			list, err := Skills()
			return map[string]any{"skills": list, "also": "agents: what you may do here. capabilities with a query: the operation for a task. actions: every action, and which ask the owner. file_history and file_restore: what you replaced or deleted."}, err
		}})
	register(&Action{Name: "licenses", Summary: "The licenses of Crimson and of what is built into it, as text. tools names the licenses of the solvers.",
		Returns: "{text}", Quiet: true,
		Run: func(c *Call) (any, error) { return map[string]any{"text": crimson.Licenses()}, nil }})
	register(&Action{Name: "skill", Summary: "Read one skill: the commands, expected numbers, limits and what to do about errors.",
		Returns: "{name, text}", Quiet: true,
		Params: schema.Obj(schema.R("name", schema.Str("Skill").Doc("A name from the skills action"))),
		Run: func(c *Call) (any, error) {
			text, err := SkillText(str(c.Args, "name"))
			if err != nil {
				return nil, err
			}
			return map[string]any{"name": str(c.Args, "name"), "text": text}, nil
		}})
}
