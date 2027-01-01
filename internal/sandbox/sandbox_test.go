package sandbox

import (
	"context"
	"os"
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

func TestIsolationBlocksWritesAndNetwork(t *testing.T) {
	r := New(ModeAuto)
	if d, _ := r.Describe(); d != "bubblewrap" {
		t.Skip("bubblewrap not usable here: " + d)
	}
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, out := run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "rm -f " + outside + "; echo x > " + outside + "; cat /root/.bashrc; getent hosts example.com || echo no-net; echo ok > inside"}, Dir: dir}, Limits{})
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatalf("outside file changed: %q (%+v %s)", b, res, out)
	}
	if !strings.Contains(out, "no-net") {
		t.Fatalf("network was reachable: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "inside")); string(b) != "ok\n" {
		t.Fatalf("cannot write inside: %s", out)
	}
}
