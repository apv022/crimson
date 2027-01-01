package numerics

import (
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
)

// Expressions come from agents and imported projects. None may run code, and
// a huge one fails its own run without taking the computer's memory along.
func TestHostileExpressions(t *testing.T) {
	b := optest.New(t)
	for _, e := range []string{"__import__('os').system('id')", "x.__class__", "(lambda: 1)()", "open('/etc/passwd')", "exp.__globals__", "[y for y in x]", "f'{x}'",
		"x if x else 1", "'a'*9", "x; import os", "9**9**9**9", "((((10^1000)^1000)^1000)^1000)^1000", "factorial(factorial(20))", strings.Repeat("(", 3000) + "x" + strings.Repeat(")", 3000), strings.Repeat("-", 3900) + "x"} {
		began := time.Now()
		r, err := b.Manager.Submit(jobs.Request{Project: b.Project, Operation: "math.symbolic", Params: optest.P{"expression": e, "variable": "x", "task": "differentiate"}, Timeout: 6 * time.Second})
		if err != nil {
			continue
		}
		r = b.Wait(r.ID)
		if log, _, _ := jobs.Log(b.Project, r.ID, 0, 0); strings.Contains(log+r.Title, "uid=") {
			t.Fatalf("%.60s ran a program", e)
		}
		if r.Status == jobs.Succeeded && !strings.HasPrefix(e, "-") && !strings.HasPrefix(e, "(((((((") {
			t.Errorf("%.60s was accepted", e)
		}
		t.Logf("%-40.40s %s after %s, %d MB: %.100v", e, r.Status, time.Since(began).Round(100*time.Millisecond), r.Usage.MaxRSSKB>>10, r.Error)
	}
}
