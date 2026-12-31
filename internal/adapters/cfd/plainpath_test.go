package cfd

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/apv022/crimson/internal/project"
)

// A project folder with spaces, as made from "Lid-driven cavity".
func TestProjectPathWithSpaces(t *testing.T) {
	m, _ := manager(t)
	p, err := project.Create(filepath.Join(t.TempDir(), "my channel flow's folder"), "Spaced", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(context.Background()) })
	r := run(t, m, p, "cfd.channel", map[string]any{"cells": 10.0})
	if len(r.Artifacts) == 0 {
		t.Fatal("the results were not moved back into the run")
	}
}
