// Package sandbox runs solver processes with bounded resources: a clean
// environment, a private HOME, resource limits, a wall-clock timeout, a bound
// on memory and processes, and an isolation that can only write to the job's
// working folder and has no network. There are two kinds: bubblewrap's
// namespaces where those work, and otherwise Landlock with a system call
// filter, which needs neither privileges nor another program.
//
// Solver input decks are programs (SPICE .control blocks, Gmsh SystemCall,
// OpenFOAM codeStream and so on), so keyword filtering is never the boundary;
// this package is.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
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
	ModeAuto     = "auto"     // isolate; without a way to, run only for the owner
	ModeRequired = "required" // refuse to run without isolation
	ModeOff      = "off"      // process limits only
)

// Limits bound one process.
type Limits struct {
	Timeout  time.Duration // wall clock; 0 means the default
	CPU      time.Duration // CPU seconds (RLIMIT_CPU); 0 derives from Timeout
	MemoryMB int           // address space of each process (RLIMIT_AS); 0 means unlimited
	FileMB   int           // largest file written (RLIMIT_FSIZE)
	Threads  int           // OMP_NUM_THREADS and friends

	MaxMemoryMB int // memory in use by all processes together; 0 means the default
	Processes   int // processes at once; 0 means the default
}

// Defaults applied to zero fields.
const (
	DefaultTimeout = 30 * time.Minute
	DefaultFileMB  = 4096

	DefaultProcesses  = 512
	threadsPerProcess = 8 // on average; bounds threads together with Processes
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
	Trace    bool     // allow ptrace on its own processes (sanitizers need it)
	Stdout   io.Writer
	Stderr   io.Writer
	PathDirs []string // prepended to PATH
}

// Device gives a process one device node under the name As. Without isolation
// the process sees the real name; see DeviceName.
type Device struct{ Path, As string }

// DeviceName is the name under which a process started now will see d.
func (r *Runner) DeviceName(d Device) string {
	if how, err := r.Isolated(); err == nil && how == bubblewrap {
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
	Limit    string        `json:"limit,omitempty"` // the limit that ended it, in words
}

// The kinds of isolation.
const (
	bubblewrap = "bubblewrap"
	landlock   = "landlock"
	none       = "none"
)

// Runner executes commands under a mode.
type Runner struct {
	Mode string
	// Hide lists folders no program ever sees, even when a folder around them
	// is visible: Crimson's own state, which holds the owner's key.
	Hide []string
	// Bwrap is a bubblewrap to try before the one on PATH.
	Bwrap string

	mu          sync.Mutex
	probed      bool
	kind        string // the isolation in use, or "" where none works
	bwrap       string
	sized       bool // this bubblewrap can bound a temporary folder
	abi         int  // Landlock version
	bwrapErr    error
	landlockErr error
	privFiles   []string // private files and folders in /etc
	privDirs    []string
}

// New returns a runner; mode "" means auto.
func New(mode string) *Runner {
	if mode == "" {
		mode = ModeAuto
	}
	return &Runner{Mode: mode}
}

// Variables that narrow the choice, to test the weaker ways on a computer that
// has the stronger ones. Neither can switch isolation off.
const (
	envIsolation = "CRIMSON_TEST_ISOLATION"    // bubblewrap or landlock
	envABI       = "CRIMSON_TEST_LANDLOCK_ABI" // behave like an older Landlock
)

func (r *Runner) probe() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.probed {
		return
	}
	r.probed = true
	func() {
		if runtime.GOOS != "linux" {
			r.bwrapErr = errors.New("bubblewrap needs Linux")
			r.landlockErr = errors.New("Landlock needs Linux")
			return
		}
		r.privFiles, r.privDirs = privateSystemFiles()
		only := os.Getenv(envIsolation)
		if only != landlock {
			r.bwrapErr = r.findBwrap()
		} else {
			r.bwrapErr = errors.New("bubblewrap is switched off by " + envIsolation)
		}
		if r.bwrapErr == nil {
			r.kind = bubblewrap
		}
		if only != bubblewrap {
			r.landlockErr = r.findLandlock()
		} else {
			r.landlockErr = errors.New("Landlock is switched off by " + envIsolation)
		}
		if r.landlockErr == nil && r.kind == "" {
			r.kind = landlock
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

// findBwrap tries the bundled bubblewrap, then the installed one.
func (r *Runner) findBwrap() error {
	var tried []string
	paths := []string{r.Bwrap}
	if p, err := exec.LookPath("bwrap"); err == nil && p != r.Bwrap {
		paths = append(paths, p)
	}
	for _, p := range paths {
		if p == "" {
			continue
		}
		help, _ := exec.Command(p, "--help").CombinedOutput()
		r.sized = bytes.Contains(help, []byte("--size "))
		argv := append(append([]string{p}, r.baseBwrapArgs(false, 64)...), "--", "/bin/true")
		err := trial(&policy{Backend: bubblewrap, Argv: argv, Dir: "/", Filter: rules{Namespaces: true}})
		if err == nil {
			r.bwrap = p
			return nil
		}
		tried = append(tried, p+": "+strings.TrimPrefix(err.Error(), "bwrap: "))
	}
	if len(tried) == 0 {
		return errors.New("bubblewrap (bwrap) is not installed")
	}
	why := ""
	if b, err := os.ReadFile("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"); err == nil && strings.TrimSpace(string(b)) == "1" {
		why = "this system's AppArmor settings allow user namespaces only to programs with a profile; "
	}
	return fmt.Errorf("bubblewrap does not work here: %s%s", why, strings.Join(tried, "; "))
}

func (r *Runner) findLandlock() error {
	if !canFilter {
		return errors.New("the system call filter that Landlock isolation needs exists for x86-64 only")
	}
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	if v, err := strconv.Atoi(os.Getenv(envABI)); err == nil && v > 0 {
		abi = min(abi, v)
	}
	r.abi = abi
	p := &policy{Backend: landlock, Argv: []string{"/bin/true"}, Dir: "/", ABI: abi, Filter: r.landlockRules(false, false), Grants: systemGrants(r.hidden(nil))}
	if err := trial(p); err != nil {
		return fmt.Errorf("Landlock does not work here: %w", err)
	}
	return nil
}

func (r *Runner) landlockRules(network, trace bool) rules {
	return rules{Network: network, Trace: trace, Signals: r.abi < 6, Truncate: r.abi < 3, UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}
}

// trial runs a program that does nothing, the way a solver is run.
func trial(p *policy) error {
	cmd, status, err := launch(p)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	err = cmd.Start()
	started(cmd)
	if err != nil {
		return err
	}
	t := time.AfterFunc(10*time.Second, func() { endTree(cmd.Process.Pid) })
	err = cmd.Wait()
	t.Stop()
	var rep report
	if status != nil {
		_ = json.NewDecoder(status).Decode(&rep)
		status.Close()
	}
	if rep.Err != "" {
		return errors.New(rep.Err)
	}
	if err != nil {
		return errors.New(firstLine(out.String(), err.Error()))
	}
	return nil
}

// Describe reports which isolation new processes get, and why not a stronger
// one.
func (r *Runner) Describe() (string, error) {
	r.probe()
	switch {
	case r.Mode == ModeOff:
		return "process limits (isolation off)", nil
	case r.kind == bubblewrap:
		return bubblewrap, nil
	case r.kind == landlock:
		return landlock + " (" + r.bwrapErr.Error() + ")", nil
	case r.Mode == ModeRequired:
		return "", r.noIsolation()
	}
	return "process limits (" + r.noIsolation().Error() + ")", nil
}

func (r *Runner) noIsolation() error {
	return fmt.Errorf("%w, and %w", r.bwrapErr, r.landlockErr)
}

// Warning is what the owner must know before running something here, or "".
func (r *Runner) Warning() string {
	r.probe()
	if r.kind != "" || r.Mode != ModeAuto {
		return ""
	}
	return "no isolation works on this computer, so this can read your files and use the network: " + r.noIsolation().Error()
}

type agentKey struct{}

// ForAgent marks work that an agent started. Where nothing isolates it, it is
// refused, unless the owner switched isolation off.
func ForAgent(ctx context.Context) context.Context { return context.WithValue(ctx, agentKey{}, true) }

// Allow reports whether work for ctx may run here.
func (r *Runner) Allow(ctx context.Context) error {
	r.probe()
	switch {
	case r.Mode == ModeOff || r.kind != "":
		return nil
	case r.Mode == ModeRequired:
		return fmt.Errorf("isolation is required but %w", r.noIsolation())
	case ctx.Value(agentKey{}) != nil:
		return fmt.Errorf("no isolation works on this computer, so agents cannot run programs here: %w", r.noIsolation())
	}
	return nil
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// systemDirs are visible to every program; on most systems they are links into
// /usr, over which bubblewrap cannot mount.
var systemDirs = []string{"/bin", "/sbin", "/lib", "/lib64", "/lib32"}

// baseBwrapArgs is what every program gets. Its temporary folders are in
// memory, and tmpMB bounds them where bubblewrap can.
func (r *Runner) baseBwrapArgs(network bool, tmpMB int) []string {
	args := []string{"--die-with-parent", "--new-session", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--cap-drop", "ALL"}
	if !network {
		args = append(args, "--unshare-net")
	}
	args = append(args, "--ro-bind", "/usr", "/usr")
	for _, d := range systemDirs {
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
	for _, f := range r.privFiles {
		args = append(args, "--ro-bind", "/dev/null", f)
	}
	for _, d := range r.privDirs {
		args = append(args, "--tmpfs", d)
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev")
	if r.sized {
		size := strconv.Itoa(tmpMB << 20)
		return append(args, "--perms", "1777", "--size", size, "--tmpfs", "/dev/shm", "--size", size, "--tmpfs", "/tmp")
	}
	return append(args, "--tmpfs", "/tmp")
}

// Start launches c. The returned Process reports the result through Wait and
// can be paused, resumed or killed with everything it spawned.
func (r *Runner) Start(ctx context.Context, c Cmd, lim Limits, onLine func(stream, line string)) (*Process, error) {
	if err := r.Allow(ctx); err != nil {
		return nil, err
	}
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
	if lim.MaxMemoryMB <= 0 {
		lim.MaxMemoryMB = max(512, memoryMB()*3/4)
	}
	if lim.Processes <= 0 {
		lim.Processes = DefaultProcesses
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
	threads := strconv.Itoa(lim.Threads)
	env := append([]string{
		"PATH=" + pathVar(c.PathDirs), "HOME=" + home, "TMPDIR=" + tmp, "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"OMP_NUM_THREADS=" + threads, "OPENBLAS_NUM_THREADS=" + threads, "MKL_NUM_THREADS=" + threads,
		"MPLBACKEND=Agg", "PYTHONDONTWRITEBYTECODE=1", "PYTHONUNBUFFERED=1",
	}, c.Env...)
	pol := &policy{Backend: none, Argv: append([]string{path}, c.Args...), Env: env, Dir: c.Dir, Victim: true,
		CPU: uint64(lim.CPU.Seconds()) + 1, File: uint64(lim.FileMB) << 20, AS: uint64(lim.MemoryMB) << 20, Tasks: taskLimit(lim.Processes)}
	isolation, _ := r.Describe()
	switch {
	case r.Mode == ModeOff || r.kind == "":
		isolation = none + strings.TrimPrefix(isolation, "process limits")
	case r.kind == bubblewrap:
		pol.Backend, pol.Filter = bubblewrap, rules{Namespaces: true, Network: c.Network, Trace: c.Trace}
		args := append([]string{r.bwrap}, r.baseBwrapArgs(c.Network, lim.MaxMemoryMB/2)...)
		bound := roots(append([]string{path}, c.ReadOnly...), c.Dir)
		for _, p := range bound {
			args = append(args, "--ro-bind-try", p, p)
		}
		args = append(args, r.hideArgs(bound)...)
		for _, p := range c.Writable {
			args = append(args, "--bind", p, p)
			args = append(args, r.hideArgs([]string{p})...)
		}
		args = append(args, protectArgs(c.Writable, c.Protect)...)
		for _, d := range c.Devices {
			args = append(args, "--dev-bind", d.Path, d.As)
		}
		// bubblewrap's own monitor does not collect the program's CPU time
		// and memory, so a shell is process one: it waits for the program
		// and passes the figures up when bubblewrap waits for the shell.
		args = append(append(args, "--bind", c.Dir, c.Dir, "--chdir", c.Dir), setenv(env)...)
		args = append(args, "--as-pid-1", "--", "/bin/sh", "-c", `"$@"; exit "$?"`, "crimson-run")
		pol.Argv = append(args, pol.Argv...)
	default:
		pol.Backend, pol.ABI, pol.Filter = landlock, r.abi, r.landlockRules(c.Network, c.Trace)
		bound := roots(append([]string{path}, c.ReadOnly...), c.Dir)
		hide := r.hidden(append(bound, c.Writable...))
		pol.Grants = systemGrants(hide)
		for _, p := range bound {
			pol.Grants = append(pol.Grants, readable(p, hide)...)
		}
		if err := pol.allowChanges(c.Writable, c.Protect, r.Hide); err != nil {
			return nil, err
		}
		pol.Tmp = tmp
		if err := pol.allowChanges([]string{c.Dir}, nil, nil); err != nil {
			return nil, err
		}
		for _, d := range c.Devices {
			pol.Grants = append(pol.Grants, grant{d.Path, llDevice})
		}
	}

	cmd, status, err := launch(pol)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	lifeline(cmd.SysProcAttr)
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
		err := cmd.Start()
		started(cmd)
		if err != nil {
			startErr <- err
			return
		}
		startErr <- nil
		exited := make(chan struct{})
		type seen struct {
			peak int64
			why  string
		}
		watched := make(chan seen, 1)
		go func() {
			peak, why := watch(cmd.Process.Pid, lim, exited)
			if why != "" {
				endTree(cmd.Process.Pid)
			}
			watched <- seen{peak, why}
		}()
		go func() {
			select {
			case <-ctx.Done():
				p.Kill()
			case <-exited:
			}
		}()
		err = cmd.Wait()
		close(exited)
		stdout.flush()
		stderr.flush()
		res := &Result{Wall: time.Since(start), Sandbox: isolation, ExitCode: -1}
		var rep report
		if status != nil && json.NewDecoder(status).Decode(&rep) == nil {
			res.ExitCode, res.UserCPU, res.SysCPU, res.MaxRSSKB = rep.Exit, rep.User, rep.Sys, rep.RSSKB
			if rep.Signal != 0 {
				res.Signal = syscall.Signal(rep.Signal).String()
			}
			if rep.Err != "" {
				emit("stderr", c.Stderr).Write([]byte("crimson: " + rep.Err + "\n"))
			}
		} else if st := cmd.ProcessState; st != nil {
			res.ExitCode, res.UserCPU, res.SysCPU = st.ExitCode(), st.UserTime(), st.SystemTime()
			if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				res.Signal = ws.Signal().String()
			}
		}
		if status != nil {
			status.Close()
		}
		// The shell reports a program killed by a signal as 128 + signal.
		if pol.Backend == bubblewrap && res.Signal == "" && res.ExitCode > 128 && res.ExitCode < 128+65 {
			res.Signal = syscall.Signal(res.ExitCode - 128).String()
		}
		w := <-watched
		res.MaxRSSKB, res.Limit = max(res.MaxRSSKB, w.peak), w.why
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
		if status != nil {
			status.Close()
		}
		return nil, fmt.Errorf("start %s: %w", filepath.Base(path), err)
	}
	return p, nil
}

func pathVar(first []string) string {
	return strings.Join(append(slices.Clone(first), "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"), ":")
}

// setenv gives a program in bubblewrap its environment.
func setenv(env []string) []string {
	var args []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			args = append(args, "--setenv", k, v)
		}
	}
	return args
}

// taskLimit is a last resort against a program that starts others faster than
// watch can count them. The kernel counts all of this user's processes, so the
// margin is wide; it does not apply to root.
func taskLimit(processes int) uint64 {
	if os.Getuid() == 0 {
		return 0
	}
	return uint64(userTasks() + processes*threadsPerProcess)
}

// allowChanges lets a program under Landlock write to dirs, except for protect.
// Landlock cannot express an exception, so where there is one the program may
// only read the folder and the monitor makes its changes.
func (p *policy) allowChanges(dirs, protect, hide []string) error {
	for _, d := range dirs {
		for _, h := range hide {
			if within(h, d) && isDir(h) {
				return fmt.Errorf("sandbox: %s holds Crimson's own data (%s), which Landlock isolation cannot hide there", d, h)
			}
		}
		p.Writable = append(p.Writable, d)
		if slices.ContainsFunc(protect, func(x string) bool { return within(x, d) }) {
			p.Changes, p.Filter.Changes = append(p.Changes, d), true
			p.Grants = append(p.Grants, grant{d, llRead})
		} else {
			p.Grants = append(p.Grants, grant{d, llRead | llWrite})
		}
	}
	p.Protect = append(p.Protect, protect...)
	return nil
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
		return slices.Contains(systemDirs, p) || p == "/" || p == "/usr" || strings.HasPrefix(p, "/usr/") || strings.HasPrefix(p, "/opt/") || strings.HasPrefix(p, "/proc") || p == "/tmp"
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

// Kill asks the programs to stop, then forces them after a short grace.
func (p *Process) Kill() {
	p.killOnce.Do(func() {
		pid := p.cmd.Process.Pid
		_ = signalAll(pid, syscall.SIGTERM)
		_ = signalAll(pid, syscall.SIGCONT)
		go func() {
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				endTree(pid)
			}
		}()
	})
}

// Pause stops every program of the job, whatever session or process group it
// moved to.
func (p *Process) Pause() error { return signalAll(p.cmd.Process.Pid, syscall.SIGSTOP) }

// Resume continues them.
func (p *Process) Resume() error { return signalAll(p.cmd.Process.Pid, syscall.SIGCONT) }

// Interrupt sends SIGINT, like Ctrl-C at a terminal.
func (p *Process) Interrupt() error { return signalAll(p.cmd.Process.Pid, syscall.SIGINT) }
