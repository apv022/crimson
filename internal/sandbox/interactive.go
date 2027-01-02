package sandbox

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Interactive describes a long-lived program that talks to a person or an
// editor: a shell on a terminal or a language server. Unlike a job it works
// in the project itself, and it only runs isolated unless the owner has
// switched isolation off.
type Interactive struct {
	Path     string
	Args     []string
	Dir      string   // working folder
	Home     string   // private HOME, writable, outside the project
	Env      []string // extra KEY=value pairs; nothing else is inherited
	Writable bool     // whether Dir may be written
	Protect  []string // paths inside Dir that stay read-only
	Hide     []string // folders inside Dir that appear empty
	ReadOnly []string // extra paths the program may read (tool prefixes)
	PathDirs []string // prepended to PATH
	FileMB   int      // largest file written
}

// Isolated reports whether interactive programs can run here, and how.
func (r *Runner) Isolated() (string, error) {
	r.probe()
	switch {
	case r.Mode == ModeOff:
		return none, nil
	case r.kind == "":
		return "", fmt.Errorf("this needs isolation, but %w", r.noIsolation())
	}
	return r.kind, nil
}

// Interactive builds the command for i. The caller connects its input and
// output, sets SysProcAttr and starts it with StartInteractive.
func (r *Runner) Interactive(i Interactive) (*exec.Cmd, error) {
	how, err := r.Isolated()
	if err != nil {
		return nil, err
	}
	for _, p := range []string{i.Path, i.Dir, i.Home} {
		if !filepath.IsAbs(p) {
			return nil, errors.New("sandbox: absolute paths are required")
		}
	}
	if i.FileMB <= 0 {
		i.FileMB = DefaultFileMB
	}
	tmp := i.Home
	if how == bubblewrap {
		tmp = "/tmp"
	}
	env := append([]string{"PATH=" + pathVar(i.PathDirs), "HOME=" + i.Home, "TMPDIR=" + tmp, "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}, i.Env...)
	pol := &policy{Backend: how, Argv: append([]string{i.Path}, i.Args...), Env: env, Dir: i.Dir, Interactive: true, File: uint64(i.FileMB) << 20}
	bound := roots(append([]string{i.Path}, i.ReadOnly...), "")
	switch how {
	case bubblewrap:
		pol.Filter = rules{Namespaces: true}
		// The controlling terminal, if any, belongs to this program alone, so
		// it may stay in our session: that is what makes job control work.
		args := append([]string{r.bwrap}, slices.DeleteFunc(r.baseBwrapArgs(false, memoryMB()/2), func(a string) bool { return a == "--new-session" })...)
		for _, p := range bound {
			args = append(args, "--ro-bind-try", p, p)
		}
		args = append(args, r.hideArgs(bound)...)
		bind := "--ro-bind"
		if i.Writable {
			bind = "--bind"
		}
		args = append(args, bind, i.Dir, i.Dir)
		if i.Writable {
			args = append(args, protectArgs([]string{i.Dir}, i.Protect)...)
		}
		for _, p := range i.Hide {
			if strings.HasPrefix(p, i.Dir+string(filepath.Separator)) {
				args = append(args, "--tmpfs", p)
			}
		}
		args = append(append(args, "--bind", i.Home, i.Home, "--chdir", i.Dir), setenv(env)...)
		pol.Argv = append(append(args, "--"), pol.Argv...)
	case landlock:
		pol.Tmp = tmp
		pol.ABI, pol.Filter = r.abi, r.landlockRules(false, false)
		hide := append(r.hidden(append(bound, i.Dir)), i.Hide...)
		pol.Grants = systemGrants(hide)
		for _, p := range bound {
			pol.Grants = append(pol.Grants, readable(p, hide)...)
		}
		if i.Writable {
			err = pol.allowChanges([]string{i.Dir}, i.Protect, hide)
		} else {
			pol.Grants = append(pol.Grants, readable(i.Dir, hide)...)
		}
		if err == nil {
			err = pol.allowChanges([]string{i.Home}, nil, nil)
		}
		if err != nil {
			return nil, err
		}
	}
	cmd, status, err := launch(pol)
	if err != nil {
		return nil, err
	}
	if status != nil {
		status.Close() // the monitor's exit code says enough
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}

// StartInteractive starts cmd so that it cannot outlive this process. The
// returned channel delivers the exit code once.
func StartInteractive(cmd *exec.Cmd) (<-chan int, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	lifeline(cmd.SysProcAttr)
	result := make(chan error, 1)
	done := make(chan int, 1)
	go func() {
		// Pdeathsig follows the starting thread, so keep it for the whole run.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started(cmd)
		if err != nil {
			result <- err
			return
		}
		result <- nil
		_ = cmd.Wait()
		code := cmd.ProcessState.ExitCode()
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
		done <- code
	}()
	if err := <-result; err != nil {
		return nil, err
	}
	return done, nil
}

// KillTree ends a process started by StartInteractive with everything below
// it.
func KillTree(pid int) { endTree(pid) }
