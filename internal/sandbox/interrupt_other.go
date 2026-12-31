//go:build unix && !linux

package sandbox

import "syscall"

// Interrupt sends SIGINT to the program and what it started.
func (p *Process) Interrupt() error { return signalTree(p.cmd.Process.Pid, syscall.SIGINT) }
