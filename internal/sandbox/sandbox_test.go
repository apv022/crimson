package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, r *Runner, c Cmd, lim Limits) (*Result, string) {
	t.Helper()
	var out strings.Builder
	res, err := r.Run(context.Background(), c, lim, func(_, line string) { out.WriteString(line + "\n") })
	if err != nil {
		t.Fatal(err)
	}
	return res, out.String()
}

func TestRunCapturesOutputAndExit(t *testing.T) {
	for _, mode := range []string{ModeOff, ModeAuto} {
		r := New(mode)
		dir := t.TempDir()
		res, out := run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "echo hello; echo oops >&2; echo $HOME; exit 3"}, Dir: dir}, Limits{})
		if res.ExitCode != 3 || !strings.Contains(out, "hello") || !strings.Contains(out, "oops") || !strings.Contains(out, filepath.Join(dir, ".home")) {
			t.Fatalf("%s: %+v %q", mode, res, out)
		}
	}
}

func TestTimeoutKillsTree(t *testing.T) {
	r := New(ModeAuto)
	start := time.Now()
	res, _ := run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "sleep 60 & sleep 60"}, Dir: t.TempDir()}, Limits{Timeout: 500 * time.Millisecond})
	if !res.TimedOut || time.Since(start) > 10*time.Second {
		t.Fatalf("not killed: %+v after %s", res, time.Since(start))
	}
}

// A process that leaves its session, its process group and its parent is
// still paused, continued and ended with the job.
func TestControlReachesEveryDescendant(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		dir := t.TempDir()
		p, err := r.Start(t.Context(), Cmd{Path: "/bin/sh", Dir: dir, Args: []string{"-c",
			`(setsid sh -c 'while :; do echo x >> tick; sleep 0.02; done' > /dev/null 2>&1 &) ; while :; do sleep 0.1; done`}}, Limits{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		size := func() int64 {
			st, err := os.Stat(filepath.Join(dir, "tick"))
			if err != nil {
				return 0
			}
			return st.Size()
		}
		grows := func() bool {
			before := size()
			time.Sleep(300 * time.Millisecond)
			return size() > before
		}
		for range 50 {
			if size() > 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !grows() {
			t.Fatal("the test program does not run")
		}
		if err := p.Pause(); err != nil {
			t.Fatal(err)
		}
		if grows() {
			t.Error("it runs on while the job is paused")
		}
		if err := p.Resume(); err != nil {
			t.Fatal(err)
		}
		if !grows() {
			t.Error("it did not continue")
		}
		_ = p.Pause()
		start := time.Now()
		p.Kill()
		res, err := p.Wait()
		if err != nil || res.Signal == "" {
			t.Errorf("%+v %v", res, err)
		}
		if grows() {
			t.Error("it outlived the job")
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("ending a paused job took %s", d)
		}
	})
}

// A real fork bomb, of bounded size in case the limit fails.
func TestForkBomb(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		start := time.Now()
		res, _ := run(t, r, Cmd{Path: "/bin/sh", Dir: t.TempDir(), Args: []string{"-c",
			`f() { if [ "$1" -gt 0 ]; then f $(($1-1)) & f $(($1-1)) & fi; sleep 20; }; f 12`}}, Limits{Timeout: time.Minute, Processes: 200})
		if !strings.Contains(res.Limit, "200 processes") || time.Since(start) > 15*time.Second {
			t.Fatalf("%+v after %s", res, time.Since(start))
		}
	})
}

// Memory that processes share counts once.
func TestSharedMemoryCountsOnce(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	each(t, func(t *testing.T, r *Runner) {
		res, out := run(t, r, Cmd{Path: py, Dir: t.TempDir(), Args: []string{"-c",
			"import os,time\nb=bytearray(300<<20)\nfor i in range(5):\n  if os.fork()==0:\n    time.sleep(1.5); os._exit(0)\ntime.sleep(2); print('ok')"}}, Limits{MaxMemoryMB: 600})
		if res.Limit != "" || !strings.Contains(out, "ok") {
			t.Fatalf("%+v %s", res, out)
		}
		if res.MaxRSSKB < 300<<10 {
			t.Errorf("recorded only %d KB", res.MaxRSSKB)
		}
	})
}

// When Crimson dies, its jobs end, also what left their session.
func TestJobsEndWithCrimson(t *testing.T) {
	if dir := os.Getenv("SANDBOX_TEST_ORPHAN"); dir != "" {
		r := New(ModeRequired)
		if _, err := r.Start(context.Background(), Cmd{Path: "/bin/sh", Dir: dir, Args: []string{"-c",
			`(setsid sh -c 'while :; do echo x >> tick; sleep 0.02; done' > /dev/null 2>&1 &) ; sleep 60`}}, Limits{}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	each(t, func(t *testing.T, r *Runner) {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run", "^TestJobsEndWithCrimson$")
		cmd.Env = append(os.Environ(), "SANDBOX_TEST_ORPHAN="+dir)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		tick := filepath.Join(dir, "tick")
		for range 100 {
			if _, err := os.Stat(tick); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if _, err := os.Stat(tick); err != nil {
			t.Fatal("the job did not start")
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		time.Sleep(500 * time.Millisecond)
		a, _ := os.ReadFile(tick)
		time.Sleep(300 * time.Millisecond)
		if b, _ := os.ReadFile(tick); len(b) != len(a) {
			t.Fatal("the job outlived Crimson")
		}
	})
}

// The environment of a solver must not act on a program outside the sandbox.
func TestEnvironmentReachesOnlyTheProgram(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		_, out := run(t, r, Cmd{Path: "/bin/sh", Dir: t.TempDir(), Args: []string{"-c", "echo \"$LD_PRELOAD\"; tr '\\0' '\\n' < /proc/$PPID/environ | grep -c PRELOAD"}, Env: []string{"LD_PRELOAD=/nowhere/x.so"}}, Limits{})
		if !strings.Contains(out, "/nowhere/x.so\n") || strings.Count(out, "ERROR: ld.so") == 0 && !strings.Contains(out, "0") {
			t.Fatalf("%q", out)
		}
	})
}

// A bundled bubblewrap comes first; one that does not work is passed over, with
// its reason.
func TestBundledBubblewrap(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "bwrap")
	put(t, broken, "#!/bin/sh\necho 'bwrap: setting up uid map: Permission denied' >&2\nexit 1\n", 0o755)
	t.Setenv(envIsolation, "")
	r := New("")
	r.Bwrap = broken
	r.probe()
	if r.bwrap == broken {
		t.Fatal("a broken bubblewrap was accepted")
	}
	t.Setenv("PATH", "/nonexistent")
	r = New("")
	r.Bwrap = broken
	how, err := r.Describe()
	if err != nil || !strings.Contains(how, "uid map: Permission denied") {
		t.Fatalf("%q %v", how, err)
	}
	if abi, _ := landlockABI(); abi > 0 && canFilter && !strings.HasPrefix(how, landlock) {
		t.Fatalf("Landlock was not used: %q", how)
	}
	res, err := r.Run(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", "true"}, Dir: t.TempDir()}, Limits{}, nil)
	if err != nil || res.Sandbox != how {
		t.Fatalf("the record says %+v, %v", res, err)
	}
}

// Without any isolation agents are refused and the owner is warned.
func TestWithoutIsolation(t *testing.T) {
	bare := func(mode string) *Runner {
		r := New(mode)
		r.once.Do(func() {})
		r.bwrapErr, r.landlockErr = errors.New("no bwrap"), errors.New("no Landlock")
		return r
	}
	c := Cmd{Path: "/bin/sh", Args: []string{"-c", "true"}, Dir: t.TempDir()}
	for _, x := range []struct {
		mode          string
		agent, owner  bool
		warning, name string
	}{{ModeAuto, false, true, "no isolation works", "none (no bwrap, and no Landlock)"}, {ModeRequired, false, false, "", ""}, {ModeOff, true, true, "", "none (isolation off)"}} {
		r := bare(x.mode)
		_, err := r.Run(ForAgent(t.Context()), c, Limits{}, nil)
		if (err == nil) != x.agent {
			t.Errorf("%s: an agent's run: %v", x.mode, err)
		}
		res, err := r.Run(t.Context(), c, Limits{}, nil)
		if (err == nil) != x.owner {
			t.Errorf("%s: the owner's run: %v", x.mode, err)
		}
		if err == nil && res.Sandbox != x.name {
			t.Errorf("%s: recorded as %q", x.mode, res.Sandbox)
		}
		if w := r.Warning(); !strings.Contains(w, x.warning) || (w == "") != (x.warning == "") {
			t.Errorf("%s: warning %q", x.mode, w)
		}
	}
}
