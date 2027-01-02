package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Landlock lets a process give up access to files, TCP and, in newer kernels,
// signals and abstract sockets, for itself and everything it starts. It needs
// no privileges and no user namespace.

// Access rights to files.
const (
	llExecute = 1 << iota
	llWriteFile
	llReadFile
	llReadDir
	llRemoveDir
	llRemoveFile
	llMakeChar
	llMakeDir
	llMakeReg
	llMakeSock
	llMakeFifo
	llMakeBlock
	llMakeSym
	llRefer    // version 2
	llTruncate // version 3
	llIoctlDev // version 5

	llFile   = llExecute | llWriteFile | llReadFile | llTruncate | llIoctlDev // what a rule on a file may hold
	llDevice = llReadFile | llWriteFile | llIoctlDev
	llRead   = llExecute | llReadFile | llReadDir
	llWrite  = llWriteFile | llRemoveDir | llRemoveFile | llMakeDir | llMakeReg | llMakeSock | llMakeFifo | llMakeSym | llRefer | llTruncate
)

// landlockABI is the kernel's Landlock version, 0 without it.
func landlockABI() (int, error) {
	v, _, e := syscall.Syscall(nrLandlockCreate, 0, 0, 1)
	switch {
	case e == syscall.ENOSYS:
		return 0, fmt.Errorf("this kernel has no Landlock (Linux 5.13 or newer is needed)")
	case e == syscall.EOPNOTSUPP:
		return 0, fmt.Errorf("Landlock is switched off on this computer (the kernel's lsm= setting)")
	case e != 0:
		return 0, fmt.Errorf("Landlock: %w", e)
	}
	return int(v), nil
}

// fsRights are the rights a Landlock version knows.
func fsRights(abi int) uint64 {
	all := uint64(llRefer - 1)
	if abi >= 2 {
		all |= llRefer
	}
	if abi >= 3 {
		all |= llTruncate
	}
	if abi >= 5 {
		all |= llIoctlDev
	}
	return all
}

// grant allows access to one file or folder and all below it.
type grant struct {
	Path   string
	Access uint64
}

// restrict applies the grants to this thread, for good.
func restrict(abi int, grants []grant, network bool) error {
	known := fsRights(abi)
	attr := struct{ fs, net, scoped uint64 }{fs: known}
	size := uintptr(8)
	if abi >= 4 {
		size = 16
		if !network {
			attr.net = 3 // bind and connect, without a rule for any port
		}
	}
	if abi >= 6 {
		size = 24
		attr.scoped = 3 // abstract sockets and signals
	}
	rs, _, e := syscall.Syscall(nrLandlockCreate, uintptr(unsafe.Pointer(&attr)), size, 0)
	if e != 0 {
		return fmt.Errorf("Landlock rule set: %w", e)
	}
	defer syscall.Close(int(rs))
	const oPath = 0x200000
	for _, g := range grants {
		fd, err := syscall.Open(g.Path, oPath|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue // as with bubblewrap's --ro-bind-try
		}
		var st syscall.Stat_t
		access := g.Access & known
		if err := syscall.Fstat(fd, &st); err == nil && st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			access &= llFile
		}
		// The kernel's structure is packed: eight bytes, then four.
		rule := [3]uint32{uint32(access), uint32(access >> 32), uint32(fd)}
		_, _, e := syscall.Syscall6(nrLandlockAdd, rs, 1, uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
		syscall.Close(fd)
		if e != 0 {
			return fmt.Errorf("Landlock rule for %s: %w", g.Path, e)
		}
	}
	if _, _, e := syscall.Syscall(nrLandlockRestrict, rs, 0, 0); e != 0 {
		return fmt.Errorf("Landlock: %w", e)
	}
	return nil
}

// readable grants reading dir except for what hide names. Landlock has no
// exceptions, so a folder that holds something hidden is granted entry by
// entry; what is created directly in it later stays out of reach, and the
// names in it can be listed.
func readable(dir string, hide []string) []grant {
	holds := false
	for _, h := range hide {
		if within(dir, h) {
			return nil
		}
		holds = holds || within(h, dir)
	}
	if !holds {
		return []grant{{dir, llRead}}
	}
	out := []grant{{dir, llReadDir}}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Type()&os.ModeSymlink == 0 { // a link's target has its own place
			out = append(out, readable(p, hide)...)
		}
	}
	return out
}

// systemGrants are what every program gets: the system's programs and
// libraries, its settings without the private ones, and a few devices.
func systemGrants(hide []string) []grant {
	var out []grant
	for _, d := range append([]string{"/usr", "/etc", "/opt", "/var/lib/texmf"}, systemDirs...) {
		out = append(out, readable(d, hide)...)
	}

	for _, d := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/tty", "/dev/ptmx"} {
		out = append(out, grant{d, llDevice})
	}
	return append(out, grant{"/dev/random", llReadFile}, grant{"/dev/urandom", llReadFile}, grant{"/proc", llReadFile | llReadDir})
}
