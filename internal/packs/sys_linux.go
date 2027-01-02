package packs

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func freeSpace(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return int64(st.Bavail) * st.Bsize, true
}

// flush writes the file system that holds dir to the disk.
func flush(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, _, e := syscall.Syscall(sysSyncfs, f.Fd(), 0, 0); e != 0 && e != syscall.ENOSYS {
		return e
	}
	return nil
}

var (
	libc        = regexp.MustCompile(`GNU C Library [^\n]*version (\d+)\.(\d+)`)
	libcFolders = []string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu", "/lib64", "/usr/lib64", "/usr/lib", "/lib"}
	cpuInfo     = "/proc/cpuinfo"
)

// host says why a pack's programs could not run on this computer.
func host(m *Manifest) error {
	if here := "linux-" + runtime.GOARCH; m.Arch != here {
		return fmt.Errorf("its programs are for %s and this computer is %s", m.Arch, here)
	}
	// The packs are built for x86-64-v2, which every processor since 2009 or so has.
	if b, err := os.ReadFile(cpuInfo); err == nil {
		if _, flags, ok := strings.Cut(string(b), "\nflags"); ok {
			flags, _, _ = strings.Cut(flags, "\n")
			for _, f := range []string{"ssse3", "sse4_1", "sse4_2", "popcnt", "cx16"} {
				if !strings.Contains(flags+" ", " "+f+" ") {
					return fmt.Errorf("its programs need a processor with %s (x86-64-v2); in a virtual machine, choose the processor type \"host\"", f)
				}
			}
		}
	}
	if m.Glibc == "" {
		return nil
	}
	for _, d := range libcFolders {
		b, err := os.ReadFile(d + "/libc.so.6")
		if err != nil {
			continue
		}
		if v := libc.FindSubmatch(b); v != nil {
			if older(string(v[1])+"."+string(v[2]), m.Glibc) {
				return fmt.Errorf("its programs need glibc %s and this system has %s.%s", m.Glibc, v[1], v[2])
			}
			return nil
		}
	}
	return fmt.Errorf("its programs need glibc %s, which this system does not have (Alpine and other musl systems are not supported)", m.Glibc)
}

func older(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range y {
		n, _ := strconv.Atoi(x[min(i, len(x)-1)])
		m, _ := strconv.Atoi(y[i])
		if n != m {
			return n < m
		}
	}
	return false
}
