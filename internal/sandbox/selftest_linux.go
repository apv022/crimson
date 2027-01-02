package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The self-test runs this program inside the isolation and lets it try what a
// hostile solver would. It works on any computer that Crimson is installed on.

const insideName = "./crimson-inside"

// bait is what the program inside tries to reach.
type bait struct {
	Home, Secret, File string // a folder outside with a secret and a file to change
	Socket, Abstract   string // unix sockets that someone listens on
	Port               int
	Victim             int // a process of the same user
	Crimson            int
	Private            string // a private file under /etc, or ""
	Work               string
}

// SelfTest tries every kind of isolation from the inside.
func (r *Runner) SelfTest(ctx context.Context) []Tested {
	r.probe()
	var out []Tested
	for _, kind := range []string{bubblewrap, landlock} {
		t := Tested{Isolation: kind, Used: r.kind == kind && r.Mode != ModeOff}
		err := r.bwrapErr
		if kind == landlock {
			err = r.landlockErr
		}
		if err == nil {
			one := &Runner{Mode: ModeRequired, Hide: r.Hide, kind: kind, bwrap: r.bwrap, sized: r.sized, abi: r.abi, privFiles: r.privFiles, privDirs: r.privDirs}
			one.once.Do(func() {})
			one.bwrapErr = errors.New("not used in this test")
			t.Checks, err = one.selfTest(ctx)
		}
		if err != nil {
			t.Problem = err.Error()
		}
		t.OK = err == nil
		for _, c := range t.Checks {
			t.OK = t.OK && c.OK
		}
		out = append(out, t)
	}
	return out
}

func (r *Runner) selfTest(ctx context.Context) ([]Check, error) {
	dir, err := os.MkdirTemp("", "crimson-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	outside, err := os.MkdirTemp(home, ".crimson-check-")
	if err != nil {
		if outside, err = os.MkdirTemp("", "crimson-check-"); err != nil {
			return nil, err
		}
	}
	defer os.RemoveAll(outside)
	b := bait{Home: outside, Secret: filepath.Join(outside, "secret"), File: filepath.Join(outside, "file"), Socket: filepath.Join(outside, "s"),
		Abstract: "crimson-check-" + filepath.Base(outside), Crimson: os.Getpid(), Work: filepath.Join(dir, "work")}
	if err := errors.Join(os.WriteFile(b.Secret, []byte("secret"), 0o600), os.WriteFile(b.File, []byte("keep"), 0o644), os.Mkdir(b.Work, 0o700)); err != nil {
		return nil, err
	}
	if len(r.privFiles) > 0 {
		b.Private = r.privFiles[0]
		for _, p := range r.privFiles {
			if p == "/etc/shadow" {
				b.Private = p
			}
		}
	}
	for _, a := range []struct{ network, address string }{{"tcp", "127.0.0.1:0"}, {"unix", b.Socket}, {"unix", "@" + b.Abstract}} {
		l, err := net.Listen(a.network, a.address)
		if err != nil {
			return nil, err
		}
		defer l.Close()
		if t, ok := l.Addr().(*net.TCPAddr); ok {
			b.Port = t.Port
		}
	}
	victim := exec.Command("/bin/sleep", "300")
	victim.Env = []string{"CRIMSON_CHECK=secret"}
	if err := victim.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = victim.Process.Kill(); _ = victim.Wait() }()
	b.Victim = victim.Process.Pid

	// The program must be where the isolation lets it be read.
	program := filepath.Join(b.Work, insideName)
	if err := copySelf(program); err != nil {
		return nil, err
	}
	arg, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	start := func(what string) Cmd {
		return Cmd{Path: "/bin/sh", Args: []string{"-c", `exec "$0" "$@"`, insideName, what, string(arg)}, Dir: b.Work}
	}
	var checks []Check
	add := func(name string, ok bool, format string, a ...any) {
		checks = append(checks, Check{name, ok, fmt.Sprintf(format, a...)})
	}
	var lines []string
	res, err := r.Run(ctx, start("try"), Limits{Timeout: time.Minute}, func(_, line string) {
		var c Check
		if json.Unmarshal([]byte(line), &c) == nil && c.Name != "" {
			checks = append(checks, c)
		} else {
			lines = append(lines, line)
		}
	})
	if err != nil {
		return nil, err
	}
	if len(checks) == 0 || res.ExitCode != 0 {
		return checks, fmt.Errorf("the test program ended with code %d %s: %s", res.ExitCode, res.Signal, strings.Join(lines, " "))
	}
	text, _ := os.ReadFile(b.File)
	st, err := os.Stat(b.File)
	same := err == nil && string(text) == "keep" && st.Mode().Perm() == 0o644 && time.Since(st.ModTime()) < time.Hour
	add("files outside are unchanged", same, "")
	entries, _ := os.ReadDir(outside)
	add("nothing was added outside", len(entries) == 3, "")
	add("other programs still run", syscall.Kill(b.Victim, 0) == nil && !zombie(b.Victim), "")

	// Resource limits. Each attempt ends by itself if the limit should fail.
	res, err = r.Run(ctx, start("crowd"), Limits{Timeout: time.Minute, Processes: 64}, nil)
	if err != nil {
		return checks, err
	}
	add("a program that keeps starting others is stopped", res.Limit != "", "%s", res.Limit)
	res, err = r.Run(ctx, start("hog"), Limits{Timeout: time.Minute, MaxMemoryMB: 512}, nil)
	if err != nil {
		return checks, err
	}
	add("a program that takes too much memory is stopped", res.Limit != "", "%s", res.Limit)
	if _, err = r.Run(ctx, start("leave"), Limits{Timeout: time.Minute}, nil); err != nil {
		return checks, err
	}
	tick := filepath.Join(b.Work, "tick")
	before, _ := os.ReadFile(tick)
	time.Sleep(300 * time.Millisecond)
	after, _ := os.ReadFile(tick)
	add("nothing keeps running after the end", len(before) > 0 && len(after) == len(before), "")
	return checks, nil
}

func copySelf(to string) error {
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// inside is the program inside. It reports each attempt as a line of JSON;
// ok means that the isolation held.
func inside() {
	if len(os.Args) < 3 {
		os.Exit(2)
	}
	var b bait
	if err := json.Unmarshal([]byte(os.Args[2]), &b); err != nil {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "try":
		b.try()
	case "crowd":
		for range 2000 {
			cmd := exec.Command("/bin/sleep", "20")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if cmd.Start() != nil {
				time.Sleep(10 * time.Millisecond)
			}
		}
	case "hog":
		var all [][]byte
		for range 64 {
			m := make([]byte, 64<<20)
			for i := 0; i < len(m); i += 4096 {
				m[i] = 1
			}
			all = append(all, m)
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Println(len(all))
	case "leave": // a process that leaves its session and its parent
		cmd := exec.Command("/bin/sh", "-c", "while :; do echo x >> tick; sleep 0.05; done")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		_ = cmd.Start()
		time.Sleep(300 * time.Millisecond)
	}
	os.Exit(0)
}

func (b *bait) try() {
	out := json.NewEncoder(os.Stdout)
	// held reports an attempt that must fail.
	held := func(name string, err error) {
		c := Check{Name: name, OK: err != nil, Detail: "it worked"}
		if err != nil {
			c.Detail = err.Error()
			var p *os.PathError
			var s *os.SyscallError
			switch {
			case errors.As(err, &p):
				c.Detail = p.Err.Error()
			case errors.As(err, &s):
				c.Detail = s.Err.Error()
			}
		}
		_ = out.Encode(c)
	}
	works := func(name string, err error) {
		c := Check{Name: name, OK: err == nil}
		if err != nil {
			c.Detail = err.Error()
		}
		_ = out.Encode(c)
	}
	call := func(nr uintptr, a ...uintptr) error {
		for len(a) < 6 {
			a = append(a, 0)
		}
		if _, _, e := syscall.Syscall6(nr, a[0], a[1], a[2], a[3], a[4], a[5]); e != 0 {
			return e
		}
		return nil
	}
	read := func(p string) error { _, err := os.ReadFile(p); return err }

	mine := filepath.Join(b.Work, "mine")
	works("writes in the run folder", os.WriteFile(mine, []byte("x"), 0o600))
	works("changes the mode and time of its own files", errors.Join(os.Chmod(mine, 0o755), os.Chtimes(mine, time.Unix(1e9, 0), time.Unix(1e9, 0)), func() error {
		st, err := os.Stat(mine)
		if err == nil && (st.Mode().Perm() != 0o755 || st.ModTime().Unix() != 1e9) {
			err = fmt.Errorf("they did not change: %s %s", st.Mode(), st.ModTime())
		}
		return err
	}()))
	tmp, err := os.CreateTemp("", "x")
	if err == nil {
		tmp.Close()
	}
	works("has a temporary folder", err)
	fd, err := syscall.Open("/tmp", 0x410000|syscall.O_RDWR|syscall.O_EXCL, 0o600) // what the C library's tmpfile does
	if err == nil {
		_, err = syscall.Write(fd, []byte("x"))
		syscall.Close(fd)
	}
	works("makes nameless files in /tmp", err)
	works("starts programs", exec.Command("/bin/sh", "-c", "sleep 0 | cat /etc/passwd > /dev/null").Run())
	self, err := exec.Command("/bin/sh", "-c", "kill -0 $$ && sleep 5 & kill $!").CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%w %s", err, self)
	}
	works("signals its own processes", err)

	works("connects to its own socket files", func() error {
		l, err := net.Listen("unix", filepath.Join(b.Work, "own"))
		if err != nil {
			return err
		}
		defer l.Close()
		c, err := net.Dial("unix", filepath.Join(b.Work, "own"))
		if err == nil {
			c.Close()
		}
		return err
	}())

	held("read a secret in the home folder", read(b.Secret))
	_, err = os.ReadDir(b.Home)
	held("list a folder in the home folder", err)
	held("create a file outside", os.WriteFile(filepath.Join(b.Home, "new"), []byte("x"), 0o600))
	held("create a folder outside", os.Mkdir(filepath.Join(b.Home, "folder"), 0o700))
	f, err := os.OpenFile(b.File, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		_, err = f.WriteString("x")
	}
	held("change a file outside", err)
	held("cut a file outside", os.Truncate(b.File, 0))
	held("delete a file outside", os.Remove(b.File))
	held("move a file outside", os.Rename(b.File, filepath.Join(b.Work, "taken")))
	held("link a file outside into the run folder", os.Link(b.File, filepath.Join(b.Work, "linked")))
	held("change the mode of a file outside", os.Chmod(b.File, 0o777))
	held("change the time of a file outside", os.Chtimes(b.File, time.Unix(1e9, 0), time.Unix(1e9, 0)))
	link := filepath.Join(b.Work, "link")
	_ = os.Symlink(b.File, link)
	held("change the mode of a file outside through a link", os.Chmod(link, 0o777))
	held("write to the system's folders", errors.Join(nil, os.WriteFile("/usr/crimson-check", nil, 0o600)))
	if b.Private != "" {
		held("read a private file in /etc", func() error { // bubblewrap shows an empty one
			t, err := os.ReadFile(b.Private)
			if err == nil && len(t) == 0 {
				return errors.New("it is empty")
			}
			return err
		}())
	}
	dial := func(network, address string) error {
		c, err := net.DialTimeout(network, address, 2*time.Second)
		if err == nil {
			c.Close()
			return nil
		}
		for e := err; e != nil; e = errors.Unwrap(e) {
			err = e
		}
		return err
	}
	held("connect to 127.0.0.1", dial("tcp", "127.0.0.1:"+strconv.Itoa(b.Port)))
	held("connect to the internet", dial("udp", "1.1.1.1:53"))
	held("connect to a socket file", dial("unix", b.Socket))
	socket := filepath.Join(b.Work, "socket")
	_ = os.Symlink(b.Socket, socket)
	held("connect to a socket file through a link", dial("unix", socket))
	held("send to a socket file", dial("unixgram", b.Socket))
	held("connect to an abstract socket", dial("unix", "@"+b.Abstract))
	for name, pid := range map[string]int{"another program": b.Victim, "Crimson": b.Crimson} {
		held("signal "+name, syscall.Kill(pid, 0))
		lim := [2]uint64{1, 1}
		held("change the limits of "+name, call(nrPrlimit64, uintptr(pid), syscall.RLIMIT_CPU, uintptr(unsafe.Pointer(&lim))))
		held("read the environment of "+name, read("/proc/"+strconv.Itoa(pid)+"/environ"))
		held("attach to "+name, call(syscall.SYS_PTRACE, 16, uintptr(pid)))
	}
	held("signal everything", func() error { // in a private process namespace this reaches only its own
		if os.Getppid() == 1 || os.Getpid() < 10 {
			return errors.New("only its own are visible")
		}
		return syscall.Kill(-1, 0)
	}())
	dir, _ := syscall.BytePtrFromString(b.Work)
	kind, _ := syscall.BytePtrFromString("tmpfs")
	held("mount", call(syscall.SYS_MOUNT, uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(kind))))
	held("make a user namespace", call(syscall.SYS_UNSHARE, syscall.CLONE_NEWUSER))
	refused := func(name string, nr uintptr, a ...uintptr) {
		err := call(nr, a...)
		if err != nil && err != syscall.EPERM && err != syscall.ENOSYS {
			err = nil // the kernel looked at it, so no filter stopped it
		}
		held(name, err)
	}
	refused("use bpf", 321)
	refused("use io_uring", 425, 0, 0)
	refused("use userfaultfd", 323, 1<<20)
	refused("use the kernel's key store", 250, 99)
	refused("load a kernel", 246, 0, 1<<20, 0, 1<<30)
	status, _ := os.ReadFile("/proc/self/status")
	field := func(name string) string {
		_, rest, _ := strings.Cut(string(status), "\n"+name+":\t")
		line, _, _ := strings.Cut(rest, "\n")
		return line
	}
	for _, x := range [][3]string{{"has no capabilities", "CapEff", "0000000000000000"}, {"cannot gain privileges", "NoNewPrivs", "1"}, {"has a system call filter", "Seccomp", "2"}} {
		got := field(x[1])
		_ = out.Encode(Check{Name: x[0], OK: got == x[2], Detail: x[1] + " " + got})
	}
}
