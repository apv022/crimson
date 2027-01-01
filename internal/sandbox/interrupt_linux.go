//go:build linux

package sandbox

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Interrupt sends SIGINT to the program and what it started, like Ctrl-C at
// a terminal. The bubblewrap processes around it are left alone, because the
// signal would end them and the program with them.
func (p *Process) Interrupt() error {
	var err error
	for _, pid := range descendants(p.cmd.Process.Pid) {
		b, rerr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
		if rerr != nil || strings.TrimSpace(string(b)) == "bwrap" {
			continue
		}
		if e := syscall.Kill(pid, syscall.SIGINT); e != nil && e != syscall.ESRCH {
			err = e
		}
	}
	return err
}
