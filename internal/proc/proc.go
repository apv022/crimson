// Package proc tells whether a process recorded earlier is still that process.
package proc

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Start is the kernel's start time of pid, or "" where it cannot be read.
func Start(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return ""
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return ""
	}
	return f[19]
}

// Alive reports whether the process with this id and start time still runs. The
// start time tells it apart from a later process given the same id.
func Alive(pid int, start string) bool {
	if pid <= 0 {
		return false
	}
	if start != "" {
		return Start(pid) == start
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
