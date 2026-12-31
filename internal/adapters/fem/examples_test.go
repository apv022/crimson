package fem

import (
	"testing"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/study"
)

// TestExamples runs every study of the two example projects and requires all
// of their checks to pass.
func TestExamples(t *testing.T) {
	for _, id := range []string{"bracket", "cantilever"} {
		t.Run(id, func(t *testing.T) {
			b := newBench(t, "freecad", "gmsh", "calculix")
			dir := t.TempDir() + "/" + id
			if err := examples.Copy(id, dir); err != nil {
				t.Fatal(err)
			}
			p, err := project.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			b.p = p
			list, err := study.List(p)
			if err != nil || len(list) == 0 {
				t.Fatalf("%v %v", list, err)
			}
			for _, s := range list {
				st, err := study.Load(p, s.ID)
				if err != nil {
					t.Error(err)
					continue
				}
				if _, _, err := st.Validate(); err != nil {
					t.Errorf("%s: %v", s.ID, err)
					continue
				}
				r := b.submit(jobs.FromStudy(p, st, jobs.Actor{}))
				t.Logf("%s: %s, check %s", s.ID, r.Status, r.Check)
				if r.Status != jobs.Succeeded {
					t.Errorf("%s: %+v", s.ID, r.Error)
					continue
				}
				for _, o := range r.Checks {
					t.Logf("  %-36s %-8s %s (%s) %s", o.Name, o.Status, o.Actual, o.Expected, o.Error)
					if o.Status != checks.Pass {
						t.Errorf("%s: %+v", s.ID, o)
					}
				}
				// Each run of a sweep has no value for checks on the sweep's own
				// metrics (extrapolated and so on), which counts as unknown.
				if r.Check != checks.Pass && !(st.Convergence != nil && r.Check == checks.Unknown) {
					t.Errorf("%s: checks %s: %+v", s.ID, r.Check, r.Checks)
				}
				for _, w := range r.Warnings {
					t.Logf("  warning: %s", w)
				}
			}
		})
	}
}
