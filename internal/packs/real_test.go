package packs

import (
	"context"
	"os"
	"testing"
)

// TestRealPacks unpacks the packs of a real build. It runs only when
// CRIMSON_TEST_PACKS names their folder, because they are large.
func TestRealPacks(t *testing.T) {
	from := os.Getenv("CRIMSON_TEST_PACKS")
	if from == "" {
		t.Skip("CRIMSON_TEST_PACKS is not set")
	}
	if os.Getenv("CRIMSON_PACKS") == "" {
		t.Setenv("CRIMSON_PACKS", t.TempDir())
	}
	s := Open()
	var names []string
	for _, n := range s.Names() {
		if _, err := s.find(s.known[n], from); err == nil {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		t.Fatalf("no packs of this build in %s", from)
	}
	phase := ""
	res, err := s.Install(context.Background(), names, Options{From: from, Report: func(p Step) {
		if p.Pack+p.Phase != phase {
			phase = p.Pack + p.Phase
			t.Logf("%s: %s %.0f%%", p.Pack, p.Phase, p.Done*100)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("installed %v, unchanged %v", res.Installed, res.Unchanged)
	for _, n := range names {
		r, err := s.Verify(context.Background(), n)
		if err != nil || !r.OK {
			t.Errorf("%s: %+v %v", n, r, err)
		}
	}
}
