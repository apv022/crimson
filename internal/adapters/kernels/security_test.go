package kernels

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
)

// Code in a kernel must stay in the sandbox even when it prepares the ground
// for what Crimson, or the owner's own Git, does next.
func TestKernelCannotEscapeLater(t *testing.T) {
	sb := sandbox.New(sandbox.ModeAuto)
	if how, err := sb.Isolated(); err != nil || how == "none" {
		t.Skip("bubblewrap not usable here")
	}
	m := kernel.NewManager(optest.Tools(), sb)
	t.Cleanup(m.Close)
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "K", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".git/hooks/sample", ".git/config", "runs/r1/run.json"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(p.Root, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Root, f), []byte("original"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.sh")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(code string) *kernel.Reply {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		r, err := m.Exec(ctx, p, "python", code)
		if err != nil {
			t.Skip(err)
		}
		return r
	}
	run("import os, glob\n" +
		"cells = [d for d in glob.glob('/tmp/crimson-kernel-*/cells')]\n" +
		"for d in cells:\n  for i in range(2, 6): os.symlink('" + victim + "', d + '/%d.py' % i)\n")
	run("# this text must not land outside\n")
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Errorf("a cell was written outside the sandbox: %q", b)
	}
	if err := m.Reset(p, "python"); err != nil {
		t.Fatal(err)
	}
	run("import os, glob, shutil\n" +
		"for d in glob.glob('/tmp/crimson-kernel-*/cells'):\n  shutil.move(d, d + '-gone'); os.symlink('" + outside + "', d)\n")
	r := run("# nor here\n")
	if items, _ := os.ReadDir(outside); len(items) != 1 {
		t.Errorf("a cell was written outside the sandbox: %v %+v", items, r)
	}
	if err := m.Reset(p, "python"); err != nil {
		t.Fatal(err)
	}
	out := run("import os\nfor f in ['.git/hooks/post-commit', '.git/config', 'runs/r1/run.json', 'notes/ok.md']:\n" +
		"  try:\n    open(f, 'w').write('changed'); print('wrote', f)\n  except OSError as e: print('refused', f)\n")
	for _, f := range []string{".git/hooks/post-commit", ".git/config", "runs/r1/run.json"} {
		if strings.Contains(out.Stdout, "wrote "+f) {
			t.Errorf("a kernel can change %s", f)
		}
	}
	if !strings.Contains(out.Stdout, "wrote notes/ok.md") {
		t.Errorf("a kernel must be able to write the project: %s%s", out.Stdout, out.Error)
	}
}
