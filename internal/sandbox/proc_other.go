//go:build unix && !linux

package sandbox

import (
	"os"
	"syscall"
)

func procAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func preferAsVictim(int) {}

func signalTree(pid int, sig syscall.Signal) error { return syscall.Kill(-pid, sig) }

func maxRSS(*os.ProcessState) int64 { return 0 }

func signalName(st *os.ProcessState) string {
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return ws.Signal().String()
	}
	return ""
}
