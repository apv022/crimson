package project

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/apv022/crimson/internal/safepath"
)

func TestCreateAndPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	p, err := Create(dir, "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Demo" || p.Legacy {
		t.Fatalf("%+v", p)
	}
	if err := p.WriteBytes("models/a.cir", []byte("x")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../x", "/etc/passwd", "a/../../x", "runs/x/run.json"} {
		if err := p.WriteBytes(bad, []byte("x")); err == nil {
			t.Errorf("wrote %q", bad)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := p.WriteBytes("link/x", []byte("x")); !errors.Is(err, safepath.ErrOutside) {
		t.Fatalf("symlink write: %v", err)
	}
	if _, err := p.ReadText("link/x"); err == nil {
		t.Fatal("read through link")
	}
	tree, _, err := p.Tree()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range tree.Children {
		if c.Name == "models" && len(c.Children) == 1 && c.Children[0].Kind == "netlist" {
			found = true
		}
		if c.Name == "runs" || c.Name == "link" {
			t.Errorf("tree shows %s", c.Name)
		}
	}
	if !found {
		t.Fatalf("tree %+v", tree)
	}
}

func TestOpenLegacyWritesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.py"), []byte("print(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Legacy {
		t.Fatal("want legacy")
	}
	items, _ := os.ReadDir(dir)
	if len(items) != 1 {
		t.Fatalf("opening wrote files: %v", items)
	}
}
