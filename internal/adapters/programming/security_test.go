package programming

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/sandbox"
)

func needIsolation(t *testing.T) {
	t.Helper()
	if how, err := sandbox.New(sandbox.ModeAuto).Isolated(); err != nil || how == "none" {
		t.Skip("bubblewrap not usable here")
	}
}

// Crimson itself is not inside the sandbox when it gathers what a build left,
// so a build must not be able to lead it out with links.
func TestBuildCannotLeadCrimsonOut(t *testing.T) {
	needIsolation(t)
	t.Run("outputs", func(t *testing.T) {
		outside := t.TempDir()
		b := optest.New(t)
		b.File("src/Makefile", "all:\n\techo firmware > planted.hex\n\trm -rf ../out\n\tln -s "+outside+" ../out\n")
		b.Wait(b.Submit("make.build", optest.P{"dir": "src"}).ID)
		if items, _ := os.ReadDir(outside); len(items) > 0 {
			t.Fatalf("the build wrote %s outside its run", items[0].Name())
		}
	})
	t.Run("second build", func(t *testing.T) {
		outside := t.TempDir()
		if err := os.MkdirAll(filepath.Join(outside, "another-folder"), 0o755); err != nil {
			t.Fatal(err)
		}
		precious := filepath.Join(outside, "another-folder", "precious")
		if err := os.WriteFile(precious, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		b := optest.New(t)
		// The first build runs in .tmp/build/src, the second in
		// .tmp/second/another-folder/src, which Crimson empties and fills.
		b.File("src/Makefile", "all:\n\techo firmware > a.hex\n\ttest -e ../../second || ln -s "+outside+" ../../second\n")
		b.Wait(b.Submit("code.reproducible", optest.P{"dir": "src", "system": "make"}).ID)
		if _, err := os.Stat(precious); err != nil {
			t.Errorf("the second build deleted files outside the run: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outside, "another-folder", "src")); err == nil {
			t.Error("the source was copied outside the run")
		}
	})
	t.Run("program", func(t *testing.T) {
		secret := t.TempDir()
		for name, text := range map[string]string{"key": "hunter2", "program": "#!/bin/sh\ncat " + secret + "/key\n"} {
			if err := os.WriteFile(filepath.Join(secret, name), []byte(text), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		b := optest.New(t)
		b.File("src/Makefile", "all:\n\tln -s "+secret+"/program linked.elf\n")
		r := b.Wait(b.Submit("make.build", optest.P{"dir": "src"}).ID)
		for _, a := range r.Artifacts {
			if filepath.Ext(a.Path) == ".elf" {
				t.Fatalf("a link counts as a build output: %+v", a)
			}
		}
		if _, _, err := jobs.Log(b.Project, r.ID, 0, 0); err != nil {
			t.Fatal(err)
		}
	})
}
