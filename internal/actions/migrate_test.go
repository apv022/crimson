package actions_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	_ "github.com/apv022/crimson/internal/adapters/all"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/workspace"
)

// A project saved by the earlier Crimson is adopted without changing any file,
// and its circuits and scenes become studies that run.
func TestMigrateEarlierProject(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "old")
	if err := os.CopyFS(root, os.DirFS("testdata/prototype-project")); err != nil {
		t.Fatal(err)
	}
	before := hashes(t, root)
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	c := actions.New(w, "test")
	defer c.Close(context.Background())
	person := jobs.Actor{Kind: "person", ID: "owner", Via: "test"}
	do := func(name string, args map[string]any, out any) {
		t.Helper()
		b, _ := json.Marshal(args)
		r, err := c.Dispatch(context.Background(), person, name, b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out != nil {
			j, _ := json.Marshal(r)
			if err := json.Unmarshal(j, out); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	var p struct{ ID string }
	do("project_open", map[string]any{"path": root}, &p)
	var rep struct{ Added, Skipped []string }
	do("migrate", map[string]any{"project": p.ID}, &rep)
	t.Logf("added %v skipped %v", rep.Added, rep.Skipped)
	for path, sum := range before {
		if got := hashes(t, root)[path]; got != sum {
			t.Errorf("%s changed", path)
		}
	}
	var studies []struct{ ID, Operation, Error string }
	do("studies", map[string]any{"project": p.ID}, &studies)
	if len(studies) < 3 {
		t.Fatalf("studies: %+v", studies)
	}
	for _, s := range studies {
		var r jobs.Record
		do("run", map[string]any{"project": p.ID, "study": s.ID, "wait": 55}, &r)
		if r.Status != jobs.Succeeded {
			t.Errorf("%s (%s): %s %+v", s.ID, s.Operation, r.Status, r.Error)
		} else {
			t.Logf("%s (%s): succeeded with %d views", s.ID, s.Operation, len(r.Views))
		}
	}
	var again struct{ Added []string }
	do("migrate", map[string]any{"project": p.ID}, &again)
	if len(again.Added) != 0 {
		t.Errorf("a second migration added %v", again.Added)
	}
}

func hashes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(root, path))
		out[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
