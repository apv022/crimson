package cad

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{
		ID: "openscad", Name: "OpenSCAD", Domain: "cad", Env: "CRIMSON_OPENSCAD", Binaries: []string{"openscad"},
		VersionArgs: []string{"--version"}, VersionRe: `version (\S+)`,
		License: "GPL-2.0-or-later", Homepage: "https://openscad.org/",
		Install: map[string]string{"apt": "openscad", "pacman": "openscad"},
	})
}

var scadName = regexp.MustCompile(`^\$?[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// openSCAD is a Code operation. The language has no way to start a program,
// but a .scad file is still a program: include, use, import and surface read
// any file the process can see and copy it into the model, and it can loop
// and allocate without bound. So agents need the owner's approval.
func openSCAD(ctx context.Context, env *op.Env) (*op.Result, error) {
	file, err := CheckInput(env, env.Str("file"), ".scad")
	if err != nil {
		return nil, err
	}
	t, err := env.Tool("openscad")
	if err != nil {
		return nil, err
	}
	args := []string{"-o", "model.stl"}
	vars, _ := env.Params["variables"].(map[string]any)
	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		if !scadName.MatchString(k) {
			return nil, fmt.Errorf("variables: %q is not an OpenSCAD variable name", k)
		}
		var v string
		switch x := vars[k].(type) {
		case float64:
			v = strconv.FormatFloat(x, 'g', -1, 64)
		case bool:
			v = strconv.FormatBool(x)
		case string:
			if strings.ContainsFunc(x, func(r rune) bool { return r < ' ' }) {
				return nil, fmt.Errorf("variables.%s: control characters are not allowed", k)
			}
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(x) + `"`
		default:
			return nil, fmt.Errorf("variables.%s: use a number, true/false or text", k)
		}
		args = append(args, "-D", k+"="+v)
	}
	var warnings []string
	var diags []op.Diagnostic
	lines := &lineSink{fn: func(l string) {
		sev := ""
		switch {
		case strings.HasPrefix(l, "ERROR:"):
			sev = "error"
		case strings.HasPrefix(l, "WARNING:"), strings.HasPrefix(l, "DEPRECATED:"):
			sev = "warning"
			if len(warnings) < 20 {
				warnings = append(warnings, "OpenSCAD: "+l)
			}
		default:
			return
		}
		d := op.Diagnostic{Severity: sev, Message: l, File: env.Str("file")}
		if m := scadLine.FindStringSubmatch(l); m != nil {
			d.Line, _ = strconv.Atoi(m[1])
		}
		if len(diags) < 100 {
			diags = append(diags, d)
		}
	}}
	if env.Limits.MemoryMB == 0 {
		env.Limits.MemoryMB = maxMemoryMB
	}
	_, err = env.Exec(ctx, t, sandbox.Cmd{Args: append(args, file), Stdout: lines, Stderr: lines})
	if err != nil {
		if len(diags) > 0 {
			return &op.Result{Diagnostics: diags}, err
		}
		return nil, err
	}
	data, err := env.Read("model.stl", maxSTLBytes)
	if err != nil {
		return nil, fmt.Errorf("OpenSCAD wrote no STL: %w", err)
	}
	m, err := ReadSTL(data)
	if err != nil {
		return &op.Result{Diagnostics: diags}, err
	}
	res := m.Report("OpenSCAD model", env.Float("density"))
	res.Warnings = append(res.Warnings, warnings...)
	res.Diagnostics = diags
	return res, nil
}

var scadLine = regexp.MustCompile(`line (\d+)`)

type lineSink struct{ fn func(string) }

// Write receives whole lines from the sandbox.
func (s *lineSink) Write(p []byte) (int, error) {
	s.fn(strings.TrimSpace(string(p)))
	return len(p), nil
}
