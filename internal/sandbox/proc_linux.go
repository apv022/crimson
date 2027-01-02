//go:build linux

package sandbox

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// statFields are the fields of /proc/PID/stat from the state (field 3) on.
func statFields(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	s := string(b)
	return strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
}

func zombie(pid int) bool {
	f := statFields(pid)
	return len(f) == 0 || f[0] == "Z" || f[0] == "X"
}

// descendants lists pid and every process below it, children first.
func descendants(pid int) []int {
	if out, ok := below(pid); ok {
		return out
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []int{pid}
	}
	children := map[int][]int{}
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if f := statFields(n); len(f) > 1 {
			ppid, _ := strconv.Atoi(f[1])
			children[ppid] = append(children[ppid], n)
		}
	}
	var out []int
	var walk func(int)
	walk = func(p int) {
		for _, c := range children[p] {
			walk(c)
		}
		out = append(out, p)
	}
	walk(pid)
	return out
}

// below is descendants through the kernel's own lists of children, which not
// every kernel offers. It is much cheaper on a busy computer.
func below(pid int) (out []int, ok bool) {
	dir := "/proc/" + strconv.Itoa(pid) + "/task/"
	entries, err := os.ReadDir(dir)
	if err != nil { // gone
		return nil, zombie(pid)
	}
	for _, e := range entries {
		b, err := os.ReadFile(dir + e.Name() + "/children")
		if err != nil {
			if _, gone := os.Stat(dir + e.Name()); gone != nil {
				continue
			}
			return nil, false
		}
		for _, f := range strings.Fields(string(b)) {
			c, _ := strconv.Atoi(f)
			list, ok := below(c)
			if !ok {
				return nil, false
			}
			out = append(out, list...)
		}
	}
	return append(out, pid), true
}

// programs lists the processes of a solver under its monitor: without the
// monitor, and without bubblewrap, which a signal would end and the solver
// with it.
func programs(monitor int) []int {
	var out []int
	for _, pid := range descendants(monitor) {
		if pid == monitor {
			continue
		}
		if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm"); err != nil || strings.TrimSpace(string(b)) == "bwrap" {
			continue
		}
		out = append(out, pid)
	}
	return out
}

// signalAll sends sig to every program, and looks again until no new ones
// have appeared, because a process can start others at any moment.
func signalAll(monitor int, sig syscall.Signal) error {
	done := map[int]bool{}
	var err error
	for range 100 {
		fresh := false
		for _, pid := range programs(monitor) {
			if done[pid] {
				continue
			}
			done[pid], fresh = true, true
			if e := syscall.Kill(pid, sig); e != nil && e != syscall.ESRCH {
				err = e
			}
		}
		if !fresh || sig != syscall.SIGSTOP && sig != syscall.SIGKILL {
			break
		}
	}
	return err
}

// lifeline makes the monitor end everything when Crimson goes away.
func lifeline(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGTERM }

// endTree ends everything a monitor watches over, at once. The monitor does
// it, because what it ends cannot be handed to another parent meanwhile. If it
// does not answer, its tree is ended from here.
func endTree(monitor int) {
	id := statFields(monitor)
	_ = syscall.Kill(monitor, syscall.SIGTERM)
	go func() {
		for range 50 {
			time.Sleep(100 * time.Millisecond)
			if now := statFields(monitor); len(now) < 20 || len(id) < 20 || now[19] != id[19] {
				return // its start time: the number may have a new owner
			}
		}
		_ = signalAll(monitor, syscall.SIGKILL)
		for _, pid := range descendants(monitor) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}()
}
