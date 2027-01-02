package sandbox

import "testing"

// The same attempts that `crimson doctor --isolation` makes.
func TestSelfTest(t *testing.T) {
	for _, r := range New("").SelfTest(t.Context()) {
		if r.Problem != "" && len(r.Checks) == 0 {
			t.Logf("%s: %s", r.Isolation, r.Problem)
			continue
		}
		if r.Problem != "" {
			t.Errorf("%s: %s", r.Isolation, r.Problem)
		}
		for _, c := range r.Checks {
			if !c.OK {
				t.Errorf("%s: %s: %s", r.Isolation, c.Name, c.Detail)
			} else {
				t.Logf("%s: %s: %s", r.Isolation, c.Name, c.Detail)
			}
		}
	}
}
