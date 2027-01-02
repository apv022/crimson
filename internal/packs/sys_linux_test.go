package packs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOtherComputers(t *testing.T) {
	dir, system := t.TempDir(), t.TempDir()
	core := makePack(t, dir, "core", "1", func(m *Manifest, _ *[]file) { m.Glibc = "2.27" }, f("bin/tool", script))
	window := makePack(t, dir, "window", "1", func(m *Manifest, _ *[]file) { m.Glibc = "2.34" }, f("lib/x", "x"))
	folders, info := libcFolders, cpuInfo
	t.Cleanup(func() { libcFolders, cpuInfo = folders, info })
	libcFolders, cpuInfo = []string{system}, filepath.Join(system, "cpuinfo")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(system, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const modern = "processor\t: 0\nflags\t\t: fpu sse sse2 ssse3 cx16 sse4_1 sse4_2 popcnt avx\n"
	write("cpuinfo", modern)
	write("libc.so.6", "\x7fELF..GNU C Library (Ubuntu GLIBC 2.31-0ubuntu9) stable release version 2.31.\n..")

	// Ubuntu 20.04 can use core and not the window.
	s := store(t, core, window)
	bad, err := s.Check([]string{"core", "window"}, dir)
	if err != nil || bad["core"] != nil || bad["window"] == nil || !strings.Contains(bad["window"].Error(), "need glibc 2.34 and this system has 2.31") {
		t.Error(bad, err)
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Error("a check changes nothing")
	}
	var no *UnsuitableError
	if err := install(s, dir, "window"); !errors.As(err, &no) {
		t.Error(err)
	}
	if err := install(s, dir, "core"); err != nil {
		t.Error(err)
	}

	write("cpuinfo", strings.Replace(modern, "sse4_2 ", "", 1))
	if bad, _ := store(t, core).Check([]string{"core"}, dir); bad["core"] == nil || !strings.Contains(bad["core"].Error(), "sse4_2") {
		t.Error(bad)
	}
	write("cpuinfo", modern)
	_ = os.Remove(filepath.Join(system, "libc.so.6"))
	if bad, _ := store(t, core).Check([]string{"core"}, dir); bad["core"] == nil || !strings.Contains(bad["core"].Error(), "musl") {
		t.Error(bad)
	}
}
