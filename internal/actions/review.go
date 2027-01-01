package actions

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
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

// review hashes and previews what an approved run would execute, so that the
// approval is bound to exactly that content.
func (c *Core) review(p *project.Project, call *Call) (inputs map[string]string, _ []workspace.Preview, request string, _ error) {
	var previews []workspace.Preview
	if code := str(call.Args, "code"); code != "" {
		text, cut := clip(code)
		previews = append(previews, workspace.Preview{Path: "code", Text: text, Truncated: cut})
	}
	req, err := c.requestFor(call, p)
	if err != nil || req == nil {
		return nil, previews, "", err
	}
	plan, err := c.Jobs.Plan(*req)
	if err != nil {
		return nil, nil, "", Errorf("bad_request", "%v", err)
	}
	root, err := req.InputRoot()
	if err != nil {
		return nil, nil, "", err
	}
	// The call names a study or a run; show what that holds.
	if str(call.Args, "study") != "" || str(call.Args, "run") != "" {
		b, err := json.MarshalIndent(map[string]any{"operation": req.Operation, "params": req.Params, "sweep": req.Sweep, "optimize": req.Optimize, "then": req.Then}, "", "  ")
		if err != nil {
			return nil, nil, "", err
		}
		text, cut := clip(string(b))
		previews = append(previews, workspace.Preview{Path: "request", Text: text, Truncated: cut})
	}
	// Code typed into a parameter reads badly inside JSON.
	showCode := func(s *schema.Schema, params map[string]any) {
		if s == nil {
			return
		}
		for _, name := range s.Names() {
			if code := str(params, name); code != "" && s.Properties[name].Format == schema.Code {
				text, cut := clip(code)
				previews = append(previews, workspace.Preview{Path: "code", Text: text, Truncated: cut})
			}
		}
	}
	showCode(plan.Operation.Params, req.Params)
	for _, st := range req.Then {
		if o, ok := op.Get(st.Operation); ok {
			showCode(o.Spec().Params, st.Params)
		}
	}
	var paths []string
	for path := range plan.Inputs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for i, path := range paths {
		if i >= previewFiles {
			text, cut := clip(strings.Join(paths[i:], "\n"))
			previews = append(previews, workspace.Preview{Path: fmt.Sprintf("%d more files, not shown here", len(paths)-i), Text: text, Truncated: cut})
			break
		}
		b, err := safepath.ReadIn(root, path, 1<<20)
		if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
			previews = append(previews, workspace.Preview{Path: path, Text: "(binary or large file)"})
			continue
		}
		text, cut := clip(string(b))
		previews = append(previews, workspace.Preview{Path: path, Text: text, Truncated: cut})
	}
	return plan.Inputs, previews, req.Fingerprint(), nil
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
