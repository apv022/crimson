//go:build unix && !linux

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Only Linux has the isolation; elsewhere a program runs as it is.

type rules struct {
	Namespaces, Network, Trace, Signals, Changes, Truncate bool
	UID, GID                                               uint32
}

type grant struct {
	Path   string
	Access uint64
}

type policy struct {
	Backend              string
	Argv, Env            []string
	Dir                  string
	Interactive, Victim  bool
	CPU, File, AS, Tasks uint64
	Grants               []grant
	ABI                  int
	Filter               rules
	Tmp                  string
	Writable, Changes    []string
	Protect              []string
}

type report struct {
	Exit, Signal int
	User, Sys    time.Duration
	RSSKB        int64
	Err          string
}

const llWrite, llRead, llDevice, canFilter = 0, 0, 0, false

func launch(p *policy) (*exec.Cmd, *os.File, error) {
	cmd := exec.Command(p.Argv[0], p.Argv[1:]...)
	cmd.Dir, cmd.Env = p.Dir, p.Env
	return cmd, nil, nil
}

func started(*exec.Cmd)                         {}
func landlockABI() (int, error)                 { return 0, errors.New("Landlock needs Linux") }
func readable(string, []string) []grant         { return nil }
func systemGrants([]string) []grant             { return nil }
func memoryMB() int                             { return 8192 }
func userTasks() int                            { return 0 }
func lifeline(*syscall.SysProcAttr)             {}
func signalAll(pid int, s syscall.Signal) error { return syscall.Kill(-pid, s) }
func endTree(pid int)                           { _ = syscall.Kill(-pid, syscall.SIGKILL) }

func watch(_ int, _ Limits, stop <-chan struct{}) (int64, string) {
	<-stop
	return 0, ""
}
