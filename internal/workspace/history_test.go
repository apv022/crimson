package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// An agent that writes in a loop pushes out its own versions, not the owner's,
// and nothing that is dropped stays on the disk.
func TestHistoryKeepsTheOwnersVersion(t *testing.T) {
	old := maxVersions
	maxVersions = 5
	defer func() { maxVersions = old }()
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "p0123456789ab"
	content := "the owner's"
	for i := range 20 {
		if err := w.KeepVersion(id, Version{Path: "a", By: "agent x"}, []byte(content)); err != nil {
			t.Fatal(err)
		}
		content = fmt.Sprint("agent ", i)
		if err := w.AgentWrote(id, "a", hash(content)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := w.Versions(id, "a")
	if err != nil || len(list) != 5 {
		t.Fatal(list, err)
	}
	if _, b, err := w.VersionContent(id, list[4].ID); err != nil || string(b) != "the owner's" || list[4].Agent {
		t.Errorf("%q %v", b, err)
	}
	if files, _ := os.ReadDir(filepath.Join(w.Dir, "history", id)); len(files) != 6 {
		t.Errorf("%d files for 5 versions and the index", len(files))
	}
	if err := w.KeepVersion("../x", Version{}, nil); err == nil {
		t.Error("a bad project id was taken")
	}
}
