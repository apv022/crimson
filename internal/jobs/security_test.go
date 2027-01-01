package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/op"
)

// An imported project can hold run folders with links in them.
func TestImportedRunsCannotLinkOut(t *testing.T) {
	_, p := newManager(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "0.json"), []byte(`{"type":"text","title":"t","text":"hunter2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(p.Root, "runs", "r1")
	if err := os.MkdirAll(run, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, "run.json"), []byte(`{"format":"crimson-run/3","id":"r1","status":"succeeded"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"output.log": filepath.Join(secret, "0.json"), "views": secret} {
		if err := os.Symlink(target, filepath.Join(run, name)); err != nil {
			t.Fatal(err)
		}
	}
	if text, _, err := Log(p, "r1", 0, 0); err == nil || strings.Contains(text, "hunter2") {
		t.Errorf("the log followed a link: %q %v", text, err)
	}
	if v, err := LoadView(p, "r1", 0, 0); err == nil {
		t.Errorf("a view followed a link: %+v", v)
	}
	var _ op.View
}
