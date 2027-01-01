package sandbox

import (
	"context"
	"testing"
	"time"
)

// The run record must carry what the program used, not what the sandbox's own
// monitor used.
func TestUsageIsTheProgramsOwn(t *testing.T) {
	r := New("")
	if _, err := r.Isolated(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	res, err := r.Run(context.Background(), Cmd{Path: "/bin/sh", Args: []string{"-c", "i=0; while [ $i -lt 400000 ]; do i=$((i+1)); done"}, Dir: dir, Writable: []string{dir}}, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cpu := res.UserCPU + res.SysCPU; cpu < 50*time.Millisecond {
		t.Fatalf("recorded %v of CPU for a busy loop", cpu)
	}
	res, err = r.Run(context.Background(), Cmd{Path: "/bin/sh", Args: []string{"-c", "kill -TERM $$"}, Dir: dir, Writable: []string{dir}}, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Signal != "terminated" || res.ExitCode == 0 {
		t.Fatalf("signal %q, exit %d", res.Signal, res.ExitCode)
	}
}
