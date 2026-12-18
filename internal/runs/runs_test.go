package runs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyRunLoads(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "runs", "old-1")
	_ = os.MkdirAll(dir, 0o755)
	legacy := `{"ok":true,"tool_id":"spice","title":"RLC","metadata":{"netlist":"* x"},"signals":[{"label":"V(n2)","unit":"V","time":[0,1],"values":[0,4.9]}],"run_id":"old-1"}`
	_ = os.WriteFile(filepath.Join(dir, "run.json"), []byte(legacy), 0o644)
	st := Store{Root: root}
	r, err := st.Load("old-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Legacy || r.Status != "done" || len(r.Signals) != 1 || r.Signals[0].Values[1] != 4.9 {
		t.Fatalf("got %+v", r)
	}
	list, err := st.List()
	if err != nil || len(list) != 1 || list[0].Title != "RLC" {
		t.Fatalf("list %+v %v", list, err)
	}
}

func TestSaveListDelete(t *testing.T) {
	st := Store{Root: t.TempDir()}
	r := &Run{ID: NewID(), Title: "a", Status: "done", OK: true, Signals: []Signal{{Label: "x", Time: []float64{0}, Values: []float64{1}}}}
	if err := st.Save(r); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(r.ID)
	if err != nil || got.Format != "crimson-run/2" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := st.Load("../etc"); err == nil {
		t.Error("bad id should fail")
	}
	if err := st.Delete(r.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.List(); len(l) != 0 {
		t.Error("run not deleted")
	}
}
