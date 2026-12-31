package actions

import (
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/workspace"
)

const (
	previewBytes = 8 << 10
	previewFiles = 8
)

// check validates a call that would start a job, without starting it.
func (c *Core) check(call *Call) error {
	ref := str(call.Args, "project")
	if ref == "" {
		return nil
	}
	p, _, err := c.Workspace.Project(ref)
	if err != nil {
		return err
	}
	req, err := c.requestFor(call, p)
	if err != nil || req == nil {
		return err
	}
	if _, err := c.Jobs.Plan(*req); err != nil {
		return Errorf("bad_request", "%v", err)
	}
	return nil
}

// reviewInputs hashes and previews what an approved run would execute, so
// the approval is bound to exactly that content.
func (c *Core) reviewInputs(p *project.Project, call *Call) (map[string]string, []workspace.Preview) {
	var previews []workspace.Preview
	if code := str(call.Args, "code"); code != "" {
		text, cut := clip(code)
		previews = append(previews, workspace.Preview{Path: "code", Text: text, Truncated: cut})
	}
	req, err := c.requestFor(call, p)
	if err != nil || req == nil {
		return nil, previews
	}
	plan, err := c.Jobs.Plan(*req)
	if err != nil {
		return nil, previews
	}
	var paths []string
	for path := range plan.Inputs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range slices.Compact(paths) {
		if len(previews) >= previewFiles {
			break
		}
		b, err := p.ReadBytes(path, 1<<20)
		if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
			previews = append(previews, workspace.Preview{Path: path, Text: "(binary or large file)"})
			continue
		}
		text, cut := clip(string(b))
		previews = append(previews, workspace.Preview{Path: path, Text: text, Truncated: cut})
	}
	return plan.Inputs, previews
}

func clip(s string) (string, bool) {
	if len(s) <= previewBytes {
		return s, false
	}
	cut := previewBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
