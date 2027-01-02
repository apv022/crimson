package sandbox

import (
	"context"
	"testing"
	"time"
)

// The run record must carry what the program used, not what the sandbox's own
// monitor used.
func TestUsageIsTheProgramsOwn(t *testing.T) {
	each(t, usageIsTheProgramsOwn)
}

func usageIsTheProgramsOwn(t *testing.T, r *Runner) {
	dir := t.TempDir()
	res, err := r.Run(context.Background(), Cmd{Path: "/bin/sh", Args: []string{"-c", "i=0; while [ $i -lt 400000 ]; do i=$((i+1)); done"}, Dir: dir, Writable: []string{dir}}, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cpu := res.UserCPU + res.SysCPU; cpu < 50*time.Millisecond || cpu > 3*res.Wall {
		t.Fatalf("recorded %v of CPU for a busy loop of %v", cpu, res.Wall)
	}
	// Crimson's own size must not show as the program's.
	if res.MaxRSSKB < 500 || res.MaxRSSKB > 30<<10 {
		t.Errorf("recorded %d KB for a small shell", res.MaxRSSKB)
	}
	res, err = r.Run(context.Background(), Cmd{Path: "/bin/sh", Args: []string{"-c", "kill -TERM $$"}, Dir: dir, Writable: []string{dir}}, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Signal != "terminated" || res.ExitCode == 0 {
		t.Fatalf("signal %q, exit %d", res.Signal, res.ExitCode)
	}
}
