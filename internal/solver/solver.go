// Package solver finds the optional external solver processes (Python,
// SciPy, ngspice) and runs them as cancellable child process groups.
package solver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ErrMissing marks a solver that is not installed.
type ErrMissing struct {
	Name string
	Hint string
}

func (e *ErrMissing) Error() string { return e.Name + " was not found. " + e.Hint }

// Python returns the interpreter used for a project's runs: $CRIMSON_PYTHON,
// then <project>/.venv/bin/python, then python3 on PATH. It never executes
// anything; callers only run the result when the user presses Run.
func Python(projectRoot string) (string, string, error) {
	if p := os.Getenv("CRIMSON_PYTHON"); p != "" {
		if lp, err := exec.LookPath(p); err == nil {
			return lp, "CRIMSON_PYTHON", nil
		}
		return "", "", &ErrMissing{Name: "Python 3", Hint: fmt.Sprintf("CRIMSON_PYTHON is set to %s, which is not an executable.", p)}
	}
	if projectRoot != "" {
		venv := filepath.Join(projectRoot, ".venv", "bin", "python")
		if st, err := os.Stat(venv); err == nil && !st.IsDir() {
			return venv, "project .venv", nil
		}
	}
	for _, name := range []string{"python3", "python"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, "PATH", nil
		}
	}
	return "", "", &ErrMissing{Name: "Python 3", Hint: "Install python3, or set CRIMSON_PYTHON to an interpreter."}
}

// Ngspice returns the ngspice binary ($NGSPICE_PATH or PATH).
func Ngspice() (string, error) {
	if p := os.Getenv("NGSPICE_PATH"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", &ErrMissing{Name: "ngspice", Hint: fmt.Sprintf("NGSPICE_PATH points to %s, which does not exist.", p)}
		}
		return p, nil
	}
	p, err := exec.LookPath("ngspice")
	if err != nil {
		return "", &ErrMissing{Name: "ngspice", Hint: "Install it (Arch: pacman -S ngspice, Debian/Ubuntu: apt install ngspice) or set NGSPICE_PATH."}
	}
	return p, nil
}

// Status is shown in the workbench's solver panel.
type Status struct {
	Python       string `json:"python"`
	PythonSource string `json:"python_source"`
	PythonOK     bool   `json:"python_ok"`
	PythonNote   string `json:"python_note,omitempty"`
	SciPy        string `json:"scipy"` // "yes", "no", "unknown"
	Ngspice      string `json:"ngspice"`
	NgspiceOK    bool   `json:"ngspice_ok"`
}

// Detect checks solvers without running anything from inside the project.
// A project .venv is reported but not executed until a run asks for it.
func Detect(projectRoot string) Status {
	var s Status
	py, src, err := Python(projectRoot)
	s.SciPy = "unknown"
	if err == nil {
		s.Python, s.PythonSource, s.PythonOK = py, src, true
		if src == "project .venv" {
			s.PythonNote = "used when you press Run; not executed while opening"
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// Not -I: that hides user-site installs (pip install --user scipy).
			// Run from an empty directory so nothing local shadows imports.
			cmd := exec.CommandContext(ctx, py, "-c", "import importlib.util,sys;sys.stdout.write('yes' if importlib.util.find_spec('scipy') else 'no')")
			if dir, err := os.MkdirTemp("", "crimson-probe-"); err == nil {
				defer os.RemoveAll(dir)
				cmd.Dir = dir
			}
			if out, err := cmd.Output(); err == nil {
				s.SciPy = strings.TrimSpace(string(out))
			}
		}
	}
	if ng, err := Ngspice(); err == nil {
		s.Ngspice, s.NgspiceOK = ng, true
	}
	return s
}

// Result of a child process run.
type Result struct {
	Stdout   []byte
	ExitCode int
	Canceled bool
}

// ErrCanceled is returned when the context was cancelled.
var ErrCanceled = errors.New("cancelled")

// Run starts cmd in its own process group. stderr (and stdout when
// stdoutTo is set) stream to w. Cancelling ctx sends SIGTERM to the group,
// then SIGKILL after a grace period.
func Run(ctx context.Context, cmd *exec.Cmd, stdin []byte, w io.Writer, streamStdout bool, timeout time.Duration) (*Result, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	if streamStdout {
		cmd.Stdout = w
	} else {
		cmd.Stdout = &out
	}
	cmd.Stderr = w
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	kill := func() {
		pgid := -cmd.Process.Pid
		_ = syscall.Kill(pgid, syscall.SIGTERM)
		select {
		case <-done:
			return
		case <-time.After(1500 * time.Millisecond):
			_ = syscall.Kill(pgid, syscall.SIGKILL)
			<-done
		}
	}
	res := &Result{}
	select {
	case err := <-done:
		res.Stdout = out.Bytes()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				res.ExitCode = ee.ExitCode()
				return res, nil
			}
			return res, err
		}
		return res, nil
	case <-ctx.Done():
		kill()
		res.Canceled = true
		res.Stdout = out.Bytes()
		return res, ErrCanceled
	case <-timer:
		kill()
		res.Stdout = out.Bytes()
		return res, fmt.Errorf("timed out after %s", timeout)
	}
}
