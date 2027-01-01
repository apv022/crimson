package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// People start Crimson inside project folders, which may come from anywhere.
// Looking for tools must not import or run anything from that folder.
func TestProbesIgnoreTheWorkingFolder(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	for _, m := range []string{"numpy", "json", "probe_only_here"} {
		if err := os.WriteFile(filepath.Join(dir, m+".py"), []byte("open("+`"`+marker+`"`+", 'w').write('x')\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	r := NewRegistry()
	if _, err := r.Python(); err != nil {
		t.Skip(err)
	}
	_, _ = r.Python("numpy")
	if _, err := r.Python("probe_only_here"); err == nil {
		t.Error("a module in the working folder counts as installed")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("looking for Python modules ran code from the working folder")
	}
}

func TestVersionProbeRunsElsewhere(t *testing.T) {
	dir, bin := t.TempDir(), filepath.Join(t.TempDir(), "probe-tool")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\npwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := version(Def{VersionArgs: []string{}}, &Tool{Path: bin}); got != "/" {
		t.Fatalf("a version probe ran in %q", got)
	}
}

func TestConfiguredNamesComeFromPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("CRIMSON_TEST_TOOL", "sh")
	got := NewRegistry().candidates(Def{Env: "CRIMSON_TEST_TOOL"})
	if len(got) != 1 || filepath.Dir(got[0]) == dir || !filepath.IsAbs(got[0]) {
		t.Fatalf("candidates %q", got)
	}
}
