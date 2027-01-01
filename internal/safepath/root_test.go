package safepath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInRootRefusesLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"dir": outside, "file": victim, "dangling": filepath.Join(outside, "new")} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"dir/victim", "file", "dangling", "../victim", "/etc/passwd"} {
		if _, err := CreateIn(root, rel, strings.NewReader("x"), 0o644); err == nil {
			t.Errorf("wrote through %s", rel)
		}
		if b, err := ReadIn(root, rel, 0); err == nil {
			t.Errorf("read %q through %s", b, rel)
		}
	}
	if _, err := MkdirIn(root, "dir/sub", 0o755); err == nil {
		t.Error("made a folder through a link")
	}
	if err := RemoveIn(root, "dir/victim"); err == nil {
		t.Error("removed through a link")
	}
	if err := RemoveIn(root, "dir"); err != nil {
		t.Error(err)
	}
	if items, _ := os.ReadDir(outside); len(items) != 1 {
		t.Errorf("the outside folder changed: %v", items)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Errorf("the victim changed: %q", b)
	}
	if p, err := CreateIn(root, "a/b/c.txt", strings.NewReader("hi"), 0o600); err != nil || p != filepath.Join(root, "a", "b", "c.txt") {
		t.Fatal(p, err)
	}
	if b, err := ReadIn(root, "a/b/c.txt", 10); err != nil || string(b) != "hi" {
		t.Fatal(string(b), err)
	}
	if _, err := ReadIn(root, "a/b/c.txt", 1); err == nil {
		t.Error("the size limit was ignored")
	}
}
