package cad

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

// maxMemoryMB bounds what a hostile or huge file can make the kernel use.
const maxMemoryMB = 12 << 10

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
	const result = ".crimson/cad.result.json"
	src, err := env.Write(".crimson/cad.py", []byte(script))
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(map[string]any{"task": task, "params": params})
	if err != nil {
		return nil, err
	}
	in, err := env.Write(".crimson/cad.params.json", b)
	if err != nil {
		return nil, err
	}
	if err := env.Remove(result); err != nil {
		return nil, err
	}
	out, err := env.Path(result)
	if err != nil {
		return nil, err
	}
	limits := env.Limits
	if env.Limits.MemoryMB == 0 {
		env.Limits.MemoryMB = maxMemoryMB
	}
	defer func() { env.Limits = limits }()
	_, runErr := env.Exec(ctx, t, sandbox.Cmd{Args: []string{src}, Env: []string{"CRIMSON_IN=" + in, "CRIMSON_OUT=" + out}})
	var res struct {
		op.Result
		Error string `json:"error"`
	}
	readErr := env.ReadJSON(result, &res)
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
	if stem := strings.TrimSuffix(clean, path.Ext(clean)); slices.Contains(outputs, stem) {
		return "", fmt.Errorf("%s: a run writes a file of this name; rename it or put it in a folder", rel)
	}
	return env.Path(clean)
}

// outputs are the names runs write at the top of the working folder, where an
// input copy of the same name would be replaced.
var outputs = []string{"bracket", "part", "assembly", "converted", "model", "mesh", "probe", "job"}
