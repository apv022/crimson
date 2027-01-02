// Package sandbox runs solver processes with bounded resources: a clean
// environment, a private HOME, resource limits, its own process group, a
// wall-clock timeout and, where bubblewrap works, a filesystem and network
// namespace that can only write to the job's working folder.
//
// Solver input decks are programs (SPICE .control blocks, Gmsh SystemCall,
// OpenFOAM codeStream and so on), so keyword filtering is never the boundary;
// this package is.
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Modes of isolation.
const (
	ModeAuto     = "auto"     // use bubblewrap when it works
	ModeRequired = "required" // refuse to run without bubblewrap
	ModeOff      = "off"      // process limits only
)

// Limits bound one process.
type Limits struct {
	Timeout  time.Duration // wall clock; 0 means the default
	CPU      time.Duration // CPU seconds (RLIMIT_CPU); 0 derives from Timeout
	MemoryMB int           // address space (RLIMIT_AS); 0 means unlimited
	FileMB   int           // largest file written (RLIMIT_FSIZE)
	Threads  int           // OMP_NUM_THREADS and friends
}

// Defaults applied to zero fields.
const (
	DefaultTimeout = 30 * time.Minute
	DefaultFileMB  = 4096
)

// Cmd describes one solver invocation.
type Cmd struct {
	Path     string   // executable
	Args     []string // arguments, not including the executable
	Dir      string   // working folder; the only writable tree by default
	Env      []string // extra KEY=value pairs
	Stdin    io.Reader
	ReadOnly []string // extra paths the process may read (tool prefixes)
	Writable []string // extra writable paths
	Protect  []string // paths inside Writable that stay read-only
	Devices  []Device // device nodes the process may use (hardware operations only)
	Network  bool     // allow network access
	Stdout   io.Writer
	Stderr   io.Writer
	PathDirs []string // prepended to PATH
}

// Device gives a process one device node under the name As. Without isolation
// the process sees the real name; see DeviceName.
type Device struct{ Path, As string }

// DeviceName is the name under which a process started now will see d.
func (r *Runner) DeviceName(d Device) string {
	if how, err := r.Isolated(); err == nil && how != "none" {
		return d.As
	}
	return d.Path
}

// Result reports how a process ended.
type Result struct {
	ExitCode int           `json:"exitCode"`
	Signal   string        `json:"signal,omitempty"`
	Wall     time.Duration `json:"wallNs"`
	UserCPU  time.Duration `json:"userCpuNs"`
	SysCPU   time.Duration `json:"sysCpuNs"`
	MaxRSSKB int64         `json:"maxRssKB"`
	Sandbox  string        `json:"sandbox"`
	TimedOut bool          `json:"timedOut,omitempty"`
}

// Runner executes commands under a mode.
type Runner struct {
	Mode string
	// Hide lists folders no program ever sees, even when a folder around them
	// is visible: Crimson's own state, which holds the owner's key.
	Hide []string
	// Bwrap is the bundled bubblewrap, used when the system has none that works.
	Bwrap string

	mu       sync.Mutex
	probed   bool
	bwrap    string
	bwrapErr error
	prlimit  string
	system   []string // arguments that cover private files in /etc
}

// New returns a runner; mode "" means auto.
func New(mode string) *Runner {
	if mode == "" {
		mode = ModeAuto
	}
	return &Runner{Mode: mode}
}

func (r *Runner) probe() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.probed {
		return
	}
	r.probed = true
	func() {
		if p, err := exec.LookPath("prlimit"); err == nil {
			r.prlimit = p
		}
		if runtime.GOOS != "linux" {
			r.bwrapErr = errors.New("bubblewrap needs Linux")
			return
		}
		// The system's own comes first: some systems let only that one make
		// user namespaces.
		r.bwrapErr = errors.New("bubblewrap (bwrap) is not installed")
		own, _ := exec.LookPath("bwrap")
		for _, p := range []string{own, r.Bwrap} {
			if p == "" || r.bwrap != "" {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			out, err := exec.CommandContext(ctx, p, append(baseBwrapArgs(false), "--", "/bin/true")...).CombinedOutput()
			cancel()
			if err != nil {
				r.bwrapErr = fmt.Errorf("bubblewrap does not work here: %s", firstLine(string(out), err.Error()))
				continue
			}
			r.bwrap, r.bwrapErr = p, nil
		}
		if r.bwrap == "" {
			return
		}
		files, dirs := privateSystemFiles()
		for _, f := range files {
			r.system = append(r.system, "--ro-bind", "/dev/null", f)
		}
		for _, d := range dirs {
			r.system = append(r.system, "--tmpfs", d)
		}
	}()
}

// Offer names the bundled bubblewrap once it is there. Nothing changes when
// this runner already has one.
func (r *Runner) Offer(bwrap string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if bwrap != "" && r.bwrap == "" {
		r.Bwrap, r.probed = bwrap, false
	}
}

// Describe reports which isolation new processes get.
func (r *Runner) Describe() (string, error) {
	r.probe()
	if r.Mode == ModeOff {
		return "process limits (isolation off)", nil
	}
	if r.bwrap != "" {
		return "bubblewrap", nil
	}
	if r.Mode == ModeRequired {
		return "", r.bwrapErr
	}
	return "process limits (" + r.bwrapErr.Error() + ")", nil
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// systemFolders are visible to every program. They are often links into /usr,
// which newer versions of bubblewrap refuse to mount on again.
var systemFolders = []string{"/bin", "/sbin", "/lib", "/lib64", "/lib32"}

func baseBwrapArgs(network bool) []string {
	args := []string{"--die-with-parent", "--new-session", "--unshare-pid", "--unshare-ipc", "--unshare-uts"}
	if !network {
		args = append(args, "--unshare-net")
	}
	args = append(args, "--ro-bind", "/usr", "/usr")
	for _, d := range systemFolders {
		st, err := os.Lstat(d)
		if err != nil {
			continue
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			if target, err := os.Readlink(d); err == nil {
				args = append(args, "--symlink", target, d)
			}
			continue
		}
		args = append(args, "--ro-bind", d, d)
	}
	for _, d := range []string{"/etc", "/opt", "/var/lib/texmf"} {
		args = append(args, "--ro-bind-try", d, d)
	}
	return append(args, "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp")
}

// Start launches c. The returned Process reports the result through Wait and
// can be paused, resumed or killed with everything it spawned.
func (r *Runner) Start(ctx context.Context, c Cmd, lim Limits, onLine func(stream, line string)) (*Process, error) {
	r.probe()
	if c.Dir == "" || !filepath.IsAbs(c.Dir) {
		return nil, errors.New("sandbox: an absolute working folder is required")
	}
	// An earlier step could have put a link here, and its target would be
	// mounted writable.
	if st, err := os.Lstat(c.Dir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("sandbox: %s is not a folder", filepath.Base(c.Dir))
	}
	if lim.Timeout <= 0 {
		lim.Timeout = DefaultTimeout
	}
	if lim.FileMB <= 0 {
		lim.FileMB = DefaultFileMB
	}
	if lim.Threads <= 0 {
		lim.Threads = max(1, runtime.NumCPU()-1)
	}
	if lim.CPU <= 0 {
		lim.CPU = lim.Timeout * time.Duration(runtime.NumCPU())
	}
	home := filepath.Join(c.Dir, ".home")
	tmp := filepath.Join(c.Dir, ".tmp")
	for _, d := range []string{home, tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	path := c.Path
	if !filepath.IsAbs(path) {
		p, err := exec.LookPath(path)
		if err != nil {
			return nil, err
		}
		path = p
	}
	argv := append([]string{path}, c.Args...)
	if r.prlimit != "" {
		limits := []string{r.prlimit, "--cpu=" + strconv.Itoa(int(lim.CPU.Seconds())+1), "--fsize=" + strconv.Itoa(lim.FileMB<<20), "--core=0"}
		if lim.MemoryMB > 0 {
			limits = append(limits, "--as="+strconv.Itoa(lim.MemoryMB<<20))
		}
		argv = append(append(limits, "--"), argv...)
	}
	isolation := "none"
	if r.Mode != ModeOff {
		switch {
		case r.bwrap != "":
			isolation = "bubblewrap"
			args := []string{r.bwrap}
			args = append(args, baseBwrapArgs(c.Network)...)
			args = append(args, r.system...)
			bound := roots(append([]string{path}, c.ReadOnly...), c.Dir)
			for _, p := range bound {
				args = append(args, "--ro-bind-try", p, p)
			}
			args = append(args, r.hideArgs(bound)...)
			for _, p := range c.Writable {
				args = append(args, "--bind", p, p)
				args = append(args, r.hideArgs([]string{p})...)
			}
			for _, p := range c.Protect {
				args = append(args, "--ro-bind-try", p, p)
			}
			for _, d := range c.Devices {
				args = append(args, "--dev-bind", d.Path, d.As)
			}
			// bubblewrap's own monitor does not collect the program's CPU time
			// and memory, so a shell is process one: it waits for the program
			// and passes the figures up when bubblewrap waits for the shell.
			args = append(args, "--bind", c.Dir, c.Dir, "--chdir", c.Dir, "--as-pid-1", "--", "/bin/sh", "-c", `"$@"; exit "$?"`, "crimson-run")
			argv = append(args, argv...)
		case r.Mode == ModeRequired:
			return nil, fmt.Errorf("isolation is required but %w", r.bwrapErr)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = c.Dir
	threads := strconv.Itoa(lim.Threads)
	pathVar := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	if len(c.PathDirs) > 0 {
		pathVar = strings.Join(c.PathDirs, ":") + ":" + pathVar
	}
	cmd.Env = append([]string{
		"PATH=" + pathVar, "HOME=" + home, "TMPDIR=" + tmp, "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"OMP_NUM_THREADS=" + threads, "OPENBLAS_NUM_THREADS=" + threads, "MKL_NUM_THREADS=" + threads,
		"MPLBACKEND=Agg", "PYTHONDONTWRITEBYTECODE=1", "PYTHONUNBUFFERED=1",
	}, c.Env...)
	cmd.SysProcAttr = procAttr()
	cmd.Stdin = c.Stdin
	var mu sync.Mutex
	emit := func(name string, extra io.Writer) *lineWriter {
		return &lineWriter{emit: func(line string) {
			mu.Lock()
			defer mu.Unlock()
			if extra != nil {
				_, _ = io.WriteString(extra, line+"\n")
			}
			if onLine != nil {
				onLine(name, line)
			}
		}}
	}
	stdout, stderr := emit("stdout", c.Stdout), emit("stderr", c.Stderr)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// A grandchild that keeps the output open must not stall the job.
	cmd.WaitDelay = 3 * time.Second
	p := &Process{cmd: cmd, isolation: isolation, cancel: cancel, done: make(chan struct{})}
	start := time.Now()
	startErr := make(chan error, 1)
	go func() {
		// Pdeathsig follows the starting thread, so keep it for the whole run.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			startErr <- err
			return
		}
		startErr <- nil
		preferAsVictim(cmd.Process.Pid)
		exited := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				p.Kill()
			case <-exited:
			}
		}()
		err := cmd.Wait()
		close(exited)
		stdout.flush()
		stderr.flush()
		res := &Result{Wall: time.Since(start), Sandbox: isolation, ExitCode: -1}
		if st := cmd.ProcessState; st != nil {
			res.ExitCode = st.ExitCode()
			res.UserCPU, res.SysCPU = st.UserTime(), st.SystemTime()
			res.MaxRSSKB = maxRSS(st)
			res.Signal = signalName(st)
			// The shell reports a program killed by a signal as 128 + signal.
			if isolation != "none" && res.Signal == "" && res.ExitCode > 128 && res.ExitCode < 128+65 {
				res.Signal = syscall.Signal(res.ExitCode - 128).String()
			}
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
		}
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
			p.err = err
		}
		p.result = res
		cancel()
		close(p.done)
	}()
	if err := <-startErr; err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(path), err)
	}
	return p, nil
}

// Run is Start followed by Wait.
func (r *Runner) Run(ctx context.Context, c Cmd, lim Limits, onLine func(stream, line string)) (*Result, error) {
	p, err := r.Start(ctx, c, lim, onLine)
	if err != nil {
		return nil, err
	}
	return p.Wait()
}

// lineWriter splits process output into lines, breaking very long ones.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

const maxLine = 64 << 10

// Write implements io.Writer.
func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			break
		}
		w.buf = append(w.buf, p[:i]...)
		p = p[i+1:]
		w.line()
	}
	w.buf = append(w.buf, p...)
	for len(w.buf) >= maxLine {
		rest := w.buf[maxLine:]
		w.buf = w.buf[:maxLine]
		w.line()
		w.buf = append(w.buf, rest...)
	}
	return n, nil
}

func (w *lineWriter) line() {
	w.emit(strings.TrimSuffix(string(w.buf), "\r"))
	w.buf = w.buf[:0]
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.line()
	}
}

// roots turns executables and prefixes into the directories to bind, adding
// the install prefix of tools that live outside /usr. Names inside dir, the
// working folder, need no binding, and following a link that the job itself
// put there would open the link's target to it.
func roots(paths []string, dir string) []string {
	var out []string
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) || dir != "" && p != dir && within(p, dir) {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
			out = append(out, homeParts(prefixOf(real), real)...)
		}
		out = append(out, homeParts(prefixOf(p), p)...)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return slices.DeleteFunc(out, func(p string) bool {
		return p == "/" || slices.Contains(systemFolders, p) || p == "/usr" || strings.HasPrefix(p, "/usr/") || strings.HasPrefix(p, "/opt/") || strings.HasPrefix(p, "/proc") || p == "/tmp"
	})
}

func prefixOf(p string) string {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return p
	}
	dir := filepath.Dir(p)
	if filepath.Base(dir) == "bin" {
		return filepath.Dir(dir)
	}
	return dir
}

// Process is a running solver.
type Process struct {
	cmd       *exec.Cmd
	isolation string
	cancel    context.CancelFunc
	done      chan struct{}
	result    *Result
	err       error
	killOnce  sync.Once
}

// Wait blocks until the process has exited.
func (p *Process) Wait() (*Result, error) {
	<-p.done
	return p.result, p.err
}

// Done is closed when the process has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// Pid is the process id of the outermost process.
func (p *Process) Pid() int { return p.cmd.Process.Pid }

// Kill asks the process tree to stop, then forces it after a short grace.
func (p *Process) Kill() {
	p.killOnce.Do(func() {
		signalTree(p.cmd.Process.Pid, syscall.SIGCONT)
		signalTree(p.cmd.Process.Pid, syscall.SIGTERM)
		go func() {
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				signalTree(p.cmd.Process.Pid, syscall.SIGKILL)
			}
		}()
	})
}

// Pause stops the process tree with SIGSTOP.
func (p *Process) Pause() error { return signalTree(p.cmd.Process.Pid, syscall.SIGSTOP) }

// Resume continues a paused process tree.
func (p *Process) Resume() error { return signalTree(p.cmd.Process.Pid, syscall.SIGCONT) }
