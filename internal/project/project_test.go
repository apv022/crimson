package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateOpenAndPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	p, err := Create(dir, "Demo")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Demo" || p.Legacy {
		t.Fatalf("got %+v", p)
	}
	for _, d := range StandardFolders {
		if st, err := os.Stat(filepath.Join(dir, d)); err != nil || !st.IsDir() {
			t.Errorf("missing folder %s", d)
		}
	}
	if err := p.WriteText("scripts/a.py", "print(1)\n"); err != nil {
		t.Fatal(err)
	}
	q, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if txt, err := q.ReadText("scripts/a.py"); err != nil || txt != "print(1)\n" {
		t.Fatalf("read back %q %v", txt, err)
	}
	for _, bad := range []string{"../x", "/etc/passwd", "a/../../b", ""} {
		if _, err := q.Resolve(bad, true); err == nil {
			t.Errorf("Resolve(%q) should fail", bad)
		}
	}
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err == nil {
		if _, err := q.ReadText("link/secret"); err == nil {
			t.Error("reading through a symlink out of the project should fail")
		}
	}
}

func TestLegacyFolder(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "model.py"), []byte("x=1\n"), 0o644)
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Legacy {
		t.Error("a folder without crimson.json should open as legacy")
	}
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); err == nil {
		t.Error("opening must not write into the folder")
	}
	if err := p.Adopt(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); err != nil {
		t.Error("adopt should write crimson.json")
	}
}

func TestKindOf(t *testing.T) {
	for in, want := range map[string]string{"a.py": "python", "x.scene.json": "scene", "x.crimson-circuit.json": "circuit", "old.cir": "netlist", "d.csv": "csv", "r.md": "markdown", "c.json": "json"} {
		if got := KindOf(in); got != want {
			t.Errorf("KindOf(%s) = %s, want %s", in, got, want)
		}
	}
}
