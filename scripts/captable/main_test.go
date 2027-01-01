package main

import (
	"os"
	"testing"

	_ "github.com/apv022/crimson/internal/adapters/all"
	"github.com/apv022/crimson/internal/op"
)

func TestCapabilitiesAreCurrent(t *testing.T) {
	var rows []Row
	for _, o := range op.All() {
		s := o.Spec()
		rows = append(rows, Row{ID: s.ID, Domain: s.Domain, Title: s.Title, Summary: s.Summary, Risk: string(s.Risk), Needs: s.Needs})
	}
	b, err := os.ReadFile("../../docs/CAPABILITIES.md")
	if err != nil {
		t.Fatal(err)
	}
	want, err := Render(string(b), rows)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Error("docs/CAPABILITIES.md is out of date; run: crimson capabilities --json | go run ./scripts/captable docs/CAPABILITIES.md")
	}
}
