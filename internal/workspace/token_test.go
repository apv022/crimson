package workspace

import "testing"

func TestSessionTokensLiveBesideEachOther(t *testing.T) {
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, forgetA, err := w.SessionToken("mcp")
	if err != nil {
		t.Fatal(err)
	}
	b, forgetB, err := w.SessionToken("mcp")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{a, b} {
		if name, ok := w.AgentFor(s); !ok || name != "mcp" {
			t.Fatal("a second bridge disconnected the first")
		}
	}
	if got := w.AgentList(); len(got) != 1 {
		t.Fatal(got)
	}
	forgetA()
	if _, ok := w.AgentFor(a); ok {
		t.Fatal("token outlived its bridge")
	}
	if _, ok := w.AgentFor(b); !ok {
		t.Fatal("ending one bridge ended another")
	}
	forgetB()
	// Issuing a token by hand still replaces the agent's earlier one.
	c, _ := w.NewToken("raygent")
	d, _ := w.NewToken("raygent")
	if _, ok := w.AgentFor(c); ok {
		t.Fatal("old token still works")
	}
	if _, ok := w.AgentFor(d); !ok {
		t.Fatal("new token does not work")
	}
}
