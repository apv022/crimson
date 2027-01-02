package actions

import (
	"encoding/json"
	"fmt"
	"path"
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
	previewCode  = 32 << 10
	previewFiles = 8
)

// codeFiles are shown first and at greater length: a robot has dozens of mesh
// files, and the one script among them is what the owner has to read.
var codeFiles = map[string]bool{".py": true, ".m": true, ".jl": true, ".c": true, ".cc": true, ".cpp": true, ".h": true, ".hpp": true, ".ino": true,
	".go": true, ".rs": true, ".sh": true, ".mo": true, ".mos": true, ".mac": true, ".f90": true, ".s": true}

func isCode(file string) bool { return codeFiles[strings.ToLower(path.Ext(file))] }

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
	if call.Action.Name == "delete_file" {
		if b, err := p.ReadBytes(str(call.Args, "path"), 1<<20); err == nil && isText(b) && len(b) > 0 {
			text, cut := clip(string(b))
			previews = append(previews, workspace.Preview{Path: str(call.Args, "path"), Text: text, Truncated: cut})
		}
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
	sort.SliceStable(paths, func(i, j int) bool { return isCode(paths[i]) && !isCode(paths[j]) })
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
		size := previewBytes
		if isCode(path) {
			size = previewCode
		}
		text, cut := clipTo(string(b), size)
		previews = append(previews, workspace.Preview{Path: path, Text: text, Truncated: cut})
	}
	return plan.Inputs, previews, req.Fingerprint(), nil
}

func clip(s string) (string, bool) { return clipTo(s, previewBytes) }

func clipTo(s string, size int) (string, bool) {
	if len(s) <= size {
		return s, false
	}
	cut := size
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
