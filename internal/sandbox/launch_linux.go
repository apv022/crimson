package sandbox

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Every solver is started by Crimson's own program in two small steps, so no
// helper program has to be installed:
//
//   - the monitor stays as long as the solver. It adopts what the solver's
//     children leave behind, so nothing escapes cancelling, and reports the
//     exit and what was used;
//   - the second process takes on the limits, gives up its rights and turns
//     into the solver, or into bubblewrap around it.
//
// What to do arrives as JSON on a pipe, not in the arguments, which others can
// read, nor in the environment: the solver's environment (LD_PRELOAD, say)
// must not act on a program outside the sandbox.
const (
	monitorName = "crimson-monitor"
	confineName = "crimson-confine"
	self        = "/proc/self/exe" // also right after an upgrade replaced the file
)

// Descriptors of the two steps.
const (
	fdPolicy = 3
	fdStatus = 4 // the monitor's report
	fdErrors = 4 // the second process: why it could not start the solver
	fdSocket = 5 // the second process: hands over the filter's listener
)

// policy tells the two steps what to do.
type policy struct {
	Backend     string // "bubblewrap", "landlock" or "none"
	Argv, Env   []string
	Dir         string
	Parent      int // Crimson's process
	Interactive bool
	Victim      bool // the first to go when the computer runs out of memory

	CPU   uint64 // seconds
	File  uint64 // bytes
	AS    uint64 // bytes of address space
	Tasks uint64 // processes of this user; a last resort

	Grants   []grant
	ABI      int
	Filter   rules
	Tmp      string   // where nameless files for /tmp go
	Writable []string // what the solver may change
	Changes  []string // folders in which the monitor carries out the changes
	Protect  []string // parts of them that stay as they are
}

// report is what the monitor says at the end.
type report struct {
	Exit   int
	Signal int
	User   time.Duration
	Sys    time.Duration
	RSSKB  int64
	Err    string
}

// The launcher runs before main, so that the test programs of every package
// that uses the sandbox have it too.
func init() {
	if len(os.Args) == 0 {
		return
	}
	switch os.Args[0] {
	case monitorName:
		monitor()
	case confineName:
		confine()
	case insideName:
		inside()
	}
}

// launch builds the command that runs p. Its Env is empty on purpose.
func launch(p *policy) (*exec.Cmd, *os.File, error) {
	p.Parent = os.Getpid()
	b, err := json.Marshal(p)
	if err != nil {
		return nil, nil, err
	}
	in, w, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	status, statusW, err := os.Pipe()
	if err != nil {
		in.Close()
		w.Close()
		return nil, nil, err
	}
	go func() { // it may not fit in the pipe at once
		_, _ = w.Write(b)
		w.Close()
	}()
	cmd := exec.Command(self)
	cmd.Args = []string{monitorName}
	cmd.Dir = "/"
	cmd.Env = []string{"GOMAXPROCS=2"}
	cmd.ExtraFiles = []*os.File{in, statusW}
	return cmd, status, nil
}

// started closes this side's copies of what the monitor got.
func started(cmd *exec.Cmd) {
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
}

// shared is the folder that stands in for /dev/shm under Landlock.
func (p *policy) shared() string { return p.Tmp + "/.shm" }

func readPolicy() (*policy, error) {
	f := os.NewFile(fdPolicy, "policy")
	defer f.Close()
	p := &policy{}
	if err := json.NewDecoder(f).Decode(p); err != nil {
		return nil, fmt.Errorf("no instructions: %w", err)
	}
	return p, nil
}

func prctl(op, arg uintptr) error {
	if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, op, arg, 0, 0, 0, 0); e != 0 {
		return e
	}
	return nil
}

func monitor() {
	runtime.LockOSThread() // the solver dies with the thread that started it
	debug.SetGCPercent(-1)
	debug.SetMemoryLimit(64 << 20)
	syscall.CloseOnExec(fdStatus)
	status := os.NewFile(fdStatus, "status")
	p, err := readPolicy()
	var r report
	if err == nil {
		r, err = p.supervised()
	}
	if err != nil {
		r.Exit, r.Err = 126, err.Error()
		if p == nil || p.Interactive {
			fmt.Fprintln(os.Stderr, "crimson:", err)
		}
	}
	_ = json.NewEncoder(status).Encode(r)
	if r.Signal != 0 {
		os.Exit(128 + r.Signal)
	}
	os.Exit(r.Exit)
}

func (p *policy) supervised() (r report, err error) {
	signals := make(chan os.Signal, 8)
	// Ctrl-C at a terminal is for the program in it.
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	if os.Getppid() != p.Parent {
		return r, errors.New("Crimson has stopped")
	}
	const setChildSubreaper = 36
	if err := prctl(setChildSubreaper, 1); err != nil {
		return r, fmt.Errorf("adopting processes: %w", err)
	}
	policyR, policyW, err := os.Pipe()
	if err != nil {
		return r, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return r, err
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return r, err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return r, err
	}
	go func() {
		_, _ = policyW.Write(b)
		policyW.Close()
	}()
	// A session of its own, unless it shares a terminal with this one: a signal
	// to its process group must not reach the monitor.
	tty, _ := os.Readlink("/proc/self/fd/0")
	sys := &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setsid: !p.Interactive || !strings.HasPrefix(tty, "/dev/pts/")}
	pid, err := syscall.ForkExec(self, []string{confineName}, &syscall.ProcAttr{Dir: "/", Env: []string{"GOMAXPROCS=1", "GOGC=off"},
		Files: []uintptr{0, 1, 2, policyR.Fd(), errW.Fd(), uintptr(pair[1])}, Sys: sys})
	if err != nil {
		return r, fmt.Errorf("start: %w", err)
	}
	policyR.Close()
	errW.Close()
	syscall.Close(pair[1])
	if p.Backend == "landlock" {
		if fd, err := receiveFD(pair[0]); err == nil {
			go supervise(fd, p)
		}
	}
	syscall.Close(pair[0])
	problem, _ := io.ReadAll(errR) // ends when the program starts
	if null, err := os.OpenFile("/dev/null", os.O_RDWR, 0); err == nil {
		// Whoever reads the program's output must see its end.
		for fd := range 3 {
			_ = syscall.Dup3(int(null.Fd()), fd, 0)
		}
		null.Close()
	}
	go func() {
		for s := range signals {
			if s == syscall.SIGTERM || s == syscall.SIGHUP {
				killBelow()
			}
		}
	}()
	var ws syscall.WaitStatus
	for {
		got, err := syscall.Wait4(-1, &ws, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return r, fmt.Errorf("wait: %w", err)
		}
		if got == pid && (ws.Exited() || ws.Signaled()) {
			break
		}
	}
	// The run is over with its program, whatever that left running.
	for {
		got, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if err == syscall.ECHILD {
			break
		}
		if got <= 0 { // none has ended: some still live
			killBelow()
			time.Sleep(time.Millisecond)
		}
	}
	if p.Backend == "landlock" && p.Tmp != "" {
		_ = os.RemoveAll(p.shared())
	}
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &ru); err == nil {
		r.User, r.Sys, r.RSSKB = time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano()), int64(ru.Maxrss)
	}
	if len(problem) > 0 {
		return r, errors.New(string(problem))
	}
	r.Exit = ws.ExitStatus()
	if ws.Signaled() {
		r.Exit, r.Signal = -1, int(ws.Signal())
	}
	return r, nil
}

// killBelow ends every process below this one. Those of a fork bomb start new
// ones meanwhile, so it repeats until a look finds none alive.
func killBelow() {
	me := os.Getpid()
	for round := range 1000 {
		found := false
		for _, pid := range slices.Backward(descendants(me)) { // parents first: they start the others
			if pid != me && !zombie(pid) {
				found = syscall.Kill(pid, syscall.SIGKILL) == nil || found
			}
		}
		if !found {
			return
		}
		time.Sleep(time.Duration(round/10) * time.Millisecond)
	}
}

func confine() {
	runtime.LockOSThread() // rights belong to the thread that then becomes the solver
	syscall.CloseOnExec(fdErrors)
	syscall.CloseOnExec(fdSocket)
	p, err := readPolicy()
	if err == nil {
		err = p.become()
	}
	_, _ = os.NewFile(fdErrors, "errors").WriteString(err.Error())
	os.Exit(126)
}

// become turns this process into the solver; it returns only if that failed.
func (p *policy) become() error {
	if p.Victim {
		_ = os.WriteFile("/proc/self/oom_score_adj", []byte("800"), 0o644)
	}
	limit := func(what int, v uint64) error {
		if v == 0 {
			return nil
		}
		l := syscall.Rlimit{Cur: v, Max: v}
		var old syscall.Rlimit
		if syscall.Getrlimit(what, &old) == nil {
			l.Cur, l.Max = min(v, old.Max), min(v, old.Max)
		}
		if err := syscall.Setrlimit(what, &l); err != nil {
			return fmt.Errorf("resource limits: %w", err)
		}
		return nil
	}
	const rlimitNproc = 6
	if err := errors.Join(limit(syscall.RLIMIT_CPU, p.CPU), limit(syscall.RLIMIT_FSIZE, p.File), limit(rlimitNproc, p.Tasks),
		syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})); err != nil {
		return err
	}
	argv, env := p.Argv, p.Env
	dir := p.Dir
	switch p.Backend {
	case "bubblewrap":
		if f := buildFilter(p.Filter); len(f) > 0 {
			fd, err := filterPipe(f)
			if err != nil {
				return err
			}
			argv = append([]string{argv[0], "--seccomp", strconv.Itoa(fd)}, argv[1:]...)
		}
		// The program's environment is in bubblewrap's arguments; its loader
		// must not see it.
		env, dir = nil, "/"
	case "landlock":
		// A program with no rights left has nothing to gain from a setuid file.
		dropCapabilities()
		const setNoNewPrivs = 38
		if err := prctl(setNoNewPrivs, 1); err != nil {
			return fmt.Errorf("no_new_privs: %w", err)
		}
	}
	if err := syscall.Chdir(dir); err != nil {
		return fmt.Errorf("working folder: %w", err)
	}
	if p.Backend == "landlock" {
		if p.Interactive {
			p.Grants = append(p.Grants, ownTerminal()...)
		}
		if err := restrict(p.ABI, p.Grants, p.Filter.Network); err != nil {
			return err
		}
		if f, err := os.Open("/"); err == nil { // never run on trust
			if _, err = f.Readdirnames(1); err == nil {
				return errors.New("Landlock accepted the rules but does not apply them")
			}
		}
		fd, err := installFilter(buildFilter(p.Filter))
		if err != nil {
			return err
		}
		if err := syscall.Sendmsg(fdSocket, []byte{0}, syscall.UnixRights(fd), nil, 0); err != nil {
			return fmt.Errorf("handing over the filter: %w", err)
		}
	}
	// Last, because this program itself reserves more than a solver may.
	const rlimitAS = 9
	if err := limit(rlimitAS, p.AS); err != nil {
		return err
	}
	return fmt.Errorf("start %s: %w", argv[0], syscall.Exec(argv[0], argv, env))
}

// ownTerminal allows the terminal this process talks to, and no other.
func ownTerminal() []grant {

	var out []grant
	for fd := range 3 {
		if p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd)); err == nil && strings.HasPrefix(p, "/dev/pts/") {
			out = append(out, grant{p, llDevice})
		}
	}
	return out
}

// dropCapabilities matters only when Crimson runs as root.
func dropCapabilities() {
	for c := uintptr(0); c < 64; c++ {
		_ = prctl(syscall.PR_CAPBSET_DROP, c)
	}
	head := [2]uint32{0x20080522, 0}
	var none [6]uint32
	_, _, _ = syscall.RawSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&head)), uintptr(unsafe.Pointer(&none)), 0)
}

// filterPipe holds f in the form bubblewrap reads.
func filterPipe(f []insn) (int, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer w.Close()
	if err := binary.Write(w, binary.NativeEndian, f); err != nil {
		return 0, err
	}
	// A copy without close-on-exec, which also outlives r.
	return syscall.Dup(int(r.Fd()))
}

// installFilter puts f on this thread and returns the descriptor on which the
// monitor is asked.
func installFilter(f []insn) (int, error) {
	prog := struct {
		n uint16
		p *insn
	}{uint16(len(f)), &f[0]}
	const setModeFilter, newListener = 1, 1 << 3
	fd, _, e := syscall.RawSyscall(nrSeccomp, setModeFilter, newListener, uintptr(unsafe.Pointer(&prog)))
	if e != 0 {
		return 0, fmt.Errorf("system call filter: %w", e)
	}
	return int(fd), nil
}

func receiveFD(sock int) (int, error) {
	oob := make([]byte, syscall.CmsgSpace(4))
	var n int
	var err error
	for {
		_, n, _, _, err = syscall.Recvmsg(sock, make([]byte, 1), oob, syscall.MSG_CMSG_CLOEXEC)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return 0, err
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:n])
	if err != nil || len(msgs) == 0 {
		return 0, errors.New("no descriptor")
	}
	fds, err := syscall.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) == 0 {
		return 0, errors.New("no descriptor")
	}
	return fds[0], nil
}
