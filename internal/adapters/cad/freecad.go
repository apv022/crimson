package cad

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

//go:embed cad.py
var script string

func init() {
	tools.Define(tools.Def{
		ID: "freecad", Name: "FreeCAD", Domain: "cad", Env: "CRIMSON_FREECADCMD",
		Binaries:    []string{"freecadcmd", "FreeCADCmd"},
		VersionArgs: []string{"--version"}, VersionRe: `FreeCAD (\d[\w.]*)`,
		License: "LGPL-2.1-or-later", Homepage: "https://www.freecad.org/",
		Install: map[string]string{"pacman": "freecad", "other": "Ubuntu 24.04 has no package: install conda-forge's freecad into ~/.local/share/crimson/modules/freecad"},
	})
}

// RunFreeCAD runs one task of cad.py. freecadcmd exits 0 when a script fails,
// so success needs the result file that only a finished task writes.
func RunFreeCAD(ctx context.Context, env *op.Env, task string, params any) (*op.Result, error) {
	t, err := env.Tool("freecad")
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(env.Work, ".crimson")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	src, in, out := filepath.Join(dir, "cad.py"), filepath.Join(dir, "cad.params.json"), filepath.Join(dir, "cad.result.json")
	if err := os.WriteFile(src, []byte(script), 0o600); err != nil {
		return nil, err
	}
	if err := jsonx.WriteFile(in, map[string]any{"task": task, "params": params}, 0o600); err != nil {
		return nil, err
	}
	if err := os.Remove(out); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, runErr := env.Exec(ctx, t, sandbox.Cmd{Args: []string{src}, Env: []string{"CRIMSON_IN=" + in, "CRIMSON_OUT=" + out}})
	var res struct {
		op.Result
		Error string `json:"error"`
	}
	readErr := jsonx.ReadFile(out, &res)
	switch {
	case readErr == nil && res.Error != "":
		return nil, errors.New(res.Error)
	case runErr != nil:
		return nil, runErr
	case readErr != nil:
		return nil, fmt.Errorf("FreeCAD stopped without a result: %w", readErr)
	}
	return &res.Result, nil
}

// CheckInput returns the path of a file parameter relative to the working
// folder. The extension decides which reader a tool uses, and hidden folders
// may hold start-up scripts that tools run, so both are checked.
func CheckInput(env *op.Env, rel string, extensions ...string) (string, error) {
	clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if !slices.Contains(extensions, strings.ToLower(path.Ext(clean))) {
		return "", fmt.Errorf("%s: expected a %s file", rel, strings.Join(extensions, " or "))
	}
	for part := range strings.SplitSeq(clean, "/") {
		if strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("%s: files in hidden folders are not accepted", rel)
		}
	}
	return env.Path(clean)
}
