// Package pyrun runs a project's Python script in a fresh interpreter
// process and collects its console output, plots and variables.
package pyrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/apv022/crimson/internal/runs"
	"github.com/apv022/crimson/internal/solver"
)

// Result of one script run.
type Result struct {
	ExitCode  int
	Signals   []runs.Signal
	Variables []runs.Variable
	Python    string
}

// Run executes scriptPath (absolute, inside projectRoot) with the runner
// helper from solversDir. Output streams to log; outDir receives the
// runner's JSON side files.
func Run(ctx context.Context, projectRoot, scriptPath, solversDir, outDir string, log io.Writer) (*Result, error) {
	py, src, err := solver.Python(projectRoot)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(projectRoot, scriptPath)
	fmt.Fprintf(log, "$ python %s    [%s: %s]\n", rel, src, py)
	cmd := exec.Command(py, "-u", filepath.Join(solversDir, "crimson_runner.py"), scriptPath, outDir)
	cmd.Dir = projectRoot
	cmd.Env = append(os.Environ(), "CRIMSON_PROJECT="+projectRoot, "PYTHONUNBUFFERED=1", "MPLBACKEND=Agg")
	res, err := solver.Run(ctx, cmd, nil, log, true, 0)
	out := &Result{Python: py}
	if res != nil {
		out.ExitCode = res.ExitCode
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, &solver.ErrMissing{Name: "Python 3", Hint: fmt.Sprintf("%s could not be started. Install python3 or set CRIMSON_PYTHON.", py)}
		}
		return out, err
	}
	if b, err := os.ReadFile(filepath.Join(outDir, "signals.json")); err == nil {
		_ = json.Unmarshal(b, &out.Signals)
	}
	if b, err := os.ReadFile(filepath.Join(outDir, "variables.json")); err == nil {
		_ = json.Unmarshal(b, &out.Variables)
	}
	os.Remove(filepath.Join(outDir, "signals.json"))
	os.Remove(filepath.Join(outDir, "variables.json"))
	return out, nil
}
