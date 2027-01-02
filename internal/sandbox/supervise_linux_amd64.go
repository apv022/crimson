package sandbox

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// Landlock leaves gaps, and the monitor closes them by answering the
// system calls that the filter sends its way:
//
//   - it does not govern the mode and times of files, nor changes to other
//     processes of the same user, and older versions not even signals;
//   - it can open a folder for writing but not keep a part of it read-only.
//     There the solver may only read the folder, and the monitor makes the
//     changes that are allowed;
//   - it cannot give a program its own /dev/shm, which Python's worker
//     processes need, nor tell which unix socket it connects to.
//
// The monitor never lets a call through on the strength of a path it read,
// because another thread could change the text afterwards: it does the work
// itself on a file it holds open. Only numbers are checked and passed on.

type notification struct {
	ID    uint64
	PID   uint32 // the thread that called
	Flags uint32
	NR    int32
	Arch  uint32
	IP    uint64
	Args  [6]uint64
}

type answer struct {
	ID    uint64
	Val   int64
	Error int32
	Flags uint32
}

type addFD struct {
	ID       uint64
	Flags    uint32
	Src, New uint32
	NewFlags uint32
}

const (
	ioctlRecv  = 0xc0502100
	ioctlSend  = 0xc0182101
	ioctlValid = 0x40082102
	ioctlAddFD = 0x40182103

	atCwd      = -100
	noFollow   = 0x100
	emptyPath  = 0x1000
	removeDir  = 0x200
	oPath      = 0x200000
	maxPath    = 4096
	maxLinks   = 40
	openParent = oPath | syscall.O_DIRECTORY | syscall.O_CLOEXEC
)

// passOn lets the kernel carry out the call, under Landlock's rules.
const passOn = syscall.Errno(0xffff)

type supervisor struct {
	*policy
	fd     int
	me     int
	shared string // stands in for /dev/shm
}

// supervise answers until the last process under the filter is gone.
func supervise(fd int, p *policy) {
	s := &supervisor{policy: p, fd: fd, me: os.Getpid(), shared: p.shared()}
	if os.Mkdir(s.shared, 0o700) == nil || isDir(s.shared) {
		s.Changes = append(slices.Clone(s.Changes), s.shared)
	}
	syscall.Umask(0) // each request brings its own
	for {
		var n notification
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlRecv, uintptr(unsafe.Pointer(&n))); e != 0 {
			if e == syscall.EINTR || e == syscall.ENOENT {
				if s.over() {
					return
				}
				continue
			}
			return
		}
		if uint32(n.NR) == nrConnect { // may have to wait for the other side
			go func() { s.answer(&n, s.connect(&n)) }()
			continue
		}
		s.answer(&n, s.handle(&n))
	}
}

func (s *supervisor) answer(n *notification, e syscall.Errno) {
	a := answer{ID: n.ID}
	switch e {
	case 0:
	case passOn:
		a.Flags = 1
	case errAnswered:
		return
	default:
		a.Error = -int32(e)
	}
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(s.fd), ioctlSend, uintptr(unsafe.Pointer(&a)))
}

// connect makes a connection for the program on a copy of its socket: to
// socket files that it may change, and over the network where that is allowed.
func (s *supervisor) connect(n *notification) syscall.Errno {
	size := n.Args[2]
	if size < 2 || size > 128 {
		return syscall.EINVAL
	}
	addr := make([]byte, size, 129)
	if k, e := s.memory(n, n.Args[1], addr); e != 0 {
		return e
	} else if k < len(addr) {
		return syscall.EFAULT
	}
	tgid := int(n.PID)
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(tgid) + "/status"); err == nil {
		if _, rest, ok := strings.Cut(string(b), "\nTgid:\t"); ok {
			line, _, _ := strings.Cut(rest, "\n")
			tgid, _ = strconv.Atoi(line)
		}
	}
	const pidfdGetFD = 438
	pfd, _, e := syscall.Syscall(nrPidfdOpen, uintptr(tgid), 0, 0)
	if e != 0 {
		return e
	}
	defer syscall.Close(int(pfd))
	sock, _, e := syscall.Syscall(pidfdGetFD, pfd, uintptr(uint32(n.Args[0])), 0)
	if e != 0 {
		return e
	}
	defer syscall.Close(int(sock))
	if !s.valid(n) {
		return syscall.ESRCH
	}
	const soDomain = 39
	family, err := syscall.GetsockoptInt(int(sock), syscall.SOL_SOCKET, soDomain)
	if err != nil {
		return errnoOf(err)
	}
	if family == syscall.AF_UNIX && uint16(addr[0])|uint16(addr[1])<<8 == syscall.AF_UNIX {
		name, _, _ := bytes.Cut(addr[2:], []byte{0})
		if len(name) == 0 { // abstract: anyone's
			return syscall.EPERM
		}
		t, e := s.find(n, atCwd, string(name), true)
		if e != 0 {
			return e
		}
		file, e := t.file(oPath)
		syscall.Close(t.dir)
		if e != 0 {
			return e
		}
		defer syscall.Close(file)
		if !anyHolds(s.Writable, realOf(file)) {
			return syscall.EPERM
		}
		addr = append(append(addr[:2], "/proc/self/fd/"+strconv.Itoa(file)...), 0)
	}
	_, _, e = syscall.Syscall(syscall.SYS_CONNECT, sock, uintptr(unsafe.Pointer(&addr[0])), uintptr(len(addr)))
	return e
}

// over reports whether nobody is left who could ask.
func (s *supervisor) over() bool {
	p := struct {
		fd              int32
		events, revents int16
	}{fd: int32(s.fd)}
	_, _, _ = syscall.Syscall(syscall.SYS_POLL, uintptr(unsafe.Pointer(&p)), 1, 0)
	return p.revents&0x10 != 0 // POLLHUP
}

const errAnswered = syscall.Errno(0xfffe)

func (s *supervisor) handle(n *notification) syscall.Errno {
	a := n.Args
	nr := uint32(n.NR)
	at := func(i int) int64 { return int64(int32(a[i])) }
	const cwd = int64(atCwd)
	if i, ok := otherProcess[nr]; ok {
		return s.ours(int(at(i)))
	}
	if i, ok := signalCalls[nr]; ok {
		target := int(at(i))
		if nr == nrKill && target < 0 {
			return s.group(-target)
		}
		return s.ours(target)
	}
	follow := func(i int) bool { return a[i]&noFollow == 0 }
	switch nr {
	case nrChmod:
		return s.chmod(n, cwd, a[0], true, a[1])
	case nrFchmod:
		return s.chmod(n, at(0), 0, true, a[1])
	case nrFchmodat:
		return s.chmod(n, at(0), a[1], true, a[2])
	case nrFchmodat2:
		ptr := a[1]
		if a[3]&emptyPath != 0 {
			ptr = 0
		}
		return s.chmod(n, at(0), ptr, follow(3), a[2])
	case nrUtime:
		return s.times(n, cwd, a[0], true, a[1], 1)
	case nrUtimes:
		return s.times(n, cwd, a[0], true, a[1], 1000)
	case nrFutimesat:
		return s.times(n, at(0), a[1], true, a[2], 1000)
	case nrUtimensat:
		return s.times(n, at(0), a[1], follow(3), a[2], 1_000_000)

	case nrOpen:
		return s.open(n, cwd, a[0], a[1], a[2])
	case nrCreat:
		return s.open(n, cwd, a[0], syscall.O_CREAT|syscall.O_WRONLY|syscall.O_TRUNC, a[1])
	case nrOpenat:
		return s.open(n, at(0), a[1], a[2], a[3])
	case nrTruncate:
		return s.change(n, cwd, a[0], true, func(t target) syscall.Errno {
			f, e := t.file(syscall.O_WRONLY | syscall.O_NONBLOCK)
			if e != 0 {
				return e
			}
			defer syscall.Close(f)
			return errnoOf(syscall.Ftruncate(f, int64(a[1])))
		})
	case nrMkdir:
		return s.mkdir(n, cwd, a[0], a[1])
	case nrMkdirat:
		return s.mkdir(n, at(0), a[1], a[2])
	case nrMknod:
		return s.mknod(n, cwd, a[0], a[1])
	case nrMknodat:
		return s.mknod(n, at(0), a[1], a[2])
	case nrRmdir:
		return s.unlink(n, cwd, a[0], removeDir)
	case nrUnlink:
		return s.unlink(n, cwd, a[0], 0)
	case nrUnlinkat:
		return s.unlink(n, at(0), a[1], a[2])
	case nrSymlink:
		return s.symlink(n, a[0], cwd, a[1])
	case nrSymlinkat:
		return s.symlink(n, a[0], at(1), a[2])
	case nrRename:
		return s.pair(n, cwd, a[0], cwd, a[1], false, nrRenameat2, 0)
	case nrRenameat:
		return s.pair(n, at(0), a[1], at(2), a[3], false, nrRenameat2, 0)
	case nrRenameat2:
		return s.pair(n, at(0), a[1], at(2), a[3], false, nrRenameat2, a[4])
	case nrLink:
		return s.pair(n, cwd, a[0], cwd, a[1], false, nrLinkat, 0)
	case nrLinkat:
		if a[4]&emptyPath != 0 {
			return syscall.ENOENT
		}
		return s.pair(n, at(0), a[1], at(2), a[3], a[4]&0x400 != 0, nrLinkat, 0)
	}
	return syscall.EPERM
}

// ours passes on a call about pid, a process or thread, if it belongs to the
// solver. The number cannot change any more, unlike text in memory.
func (s *supervisor) ours(pid int) syscall.Errno {
	if pid == 0 {
		return passOn
	}
	for range 10000 {
		if pid <= 1 || pid == s.me {
			break
		}
		f := statFields(pid)
		if len(f) < 2 {
			return syscall.ESRCH
		}
		parent, _ := strconv.Atoi(f[1])
		if parent == s.me {
			return passOn
		}
		pid = parent
	}
	return syscall.EPERM
}

// group allows a signal to a process group that is wholly the solver's own.
func (s *supervisor) group(pgid int) syscall.Errno {
	if pgid == 1 { // everything: what the solver may reach is its own tree
		return syscall.EPERM
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return syscall.EPERM
	}
	found := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if f := statFields(pid); len(f) > 2 && f[2] == strconv.Itoa(pgid) {
			if s.ours(pid) != passOn {
				return syscall.EPERM
			}
			found = true
		}
	}
	if !found {
		return syscall.ESRCH
	}
	return passOn
}

// target is a name in a folder that the monitor holds open.
type target struct {
	dir  int
	name string
	real string // the folder's path without links, and the name
}

// file opens what the target names, which must not be a link.
func (t target) file(flags int) (int, syscall.Errno) {
	fd, err := syscall.Openat(t.dir, t.name, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	return fd, errnoOf(err)
}

func errnoOf(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	if e, ok := err.(syscall.Errno); ok {
		return e
	}
	return syscall.EIO
}

func realOf(fd int) string {
	p, _ := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	return p
}

func (s *supervisor) valid(n *notification) bool {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(s.fd), ioctlValid, uintptr(unsafe.Pointer(&n.ID)))
	return e == 0
}

func (s *supervisor) memory(n *notification, ptr uint64, b []byte) (int, syscall.Errno) {
	f, err := os.Open("/proc/" + strconv.Itoa(int(n.PID)) + "/mem")
	if err != nil {
		return 0, syscall.EFAULT
	}
	defer f.Close()
	if !s.valid(n) { // the process is gone, and its number may be another's
		return 0, syscall.ESRCH
	}
	k, _ := f.ReadAt(b, int64(ptr))
	if k == 0 {
		return 0, syscall.EFAULT
	}
	return k, 0
}

func (s *supervisor) text(n *notification, ptr uint64) (string, syscall.Errno) {
	// Up to the end of the page first: the next one may not exist.
	b := make([]byte, maxPath)
	first := maxPath - int(ptr%maxPath)
	k, e := s.memory(n, ptr, b[:first])
	if e != 0 {
		return "", e
	}
	if i := bytes.IndexByte(b[:k], 0); i >= 0 {
		return string(b[:i]), 0
	}
	if first < maxPath {
		m, _ := s.memory(n, ptr+uint64(first), b[first:])
		if i := bytes.IndexByte(b[:first+m], 0); i >= 0 {
			return string(b[:i]), 0
		}
	}
	return "", syscall.ENAMETOOLONG
}

// resolve finds what a path means to the caller. The caller closes dir.
func (s *supervisor) resolve(n *notification, dirfd int64, ptr uint64, follow bool) (target, syscall.Errno) {
	p, e := s.text(n, ptr)
	if e != 0 {
		return target{}, e
	}
	if p == "" {
		return target{}, syscall.ENOENT
	}
	return s.find(n, dirfd, p, follow)
}

func (s *supervisor) find(n *notification, dirfd int64, p string, follow bool) (target, syscall.Errno) {
	proc := "/proc/" + strconv.Itoa(int(n.PID))
	base := proc + "/cwd"
	if dirfd != atCwd {
		base = proc + "/fd/" + strconv.FormatInt(dirfd, 10)
	}
	from := -1
	defer func() {
		if from >= 0 {
			syscall.Close(from)
		}
	}()
	if !path.IsAbs(p) {
		fd, err := syscall.Open(base, openParent, 0)
		if err != nil {
			return target{}, errnoOf(err)
		}
		if from = fd; !s.valid(n) {
			return target{}, syscall.ESRCH
		}
	}
	for range maxLinks {
		if rest, ok := strings.CutPrefix(p, "/proc/self/"); ok {
			p = proc + "/" + rest
		}
		for len(p) > 1 && strings.HasSuffix(p, "/") {
			p = strings.TrimSuffix(p, "/")
		}
		dir, name := path.Split(p)
		if name == "" || name == "." || name == ".." {
			fd, err := syscall.Openat(from, p, openParent, 0)
			if err != nil {
				return target{}, errnoOf(err)
			}
			real := realOf(fd)
			up, err := syscall.Openat(fd, "..", openParent, 0)
			syscall.Close(fd)
			if err != nil {
				return target{}, errnoOf(err)
			}
			if real == "/" {
				syscall.Close(up)
				return target{}, syscall.EBUSY
			}
			return target{up, path.Base(real), real}, 0
		}
		if dir == "" {
			dir = "."
		}
		fd, err := syscall.Openat(from, dir, openParent, 0)
		if err != nil {
			return target{}, errnoOf(err)
		}
		if s.shared != "" && realOf(fd) == "/dev/shm" {
			syscall.Close(fd)
			if fd, err = syscall.Open(s.shared, openParent, 0); err != nil {
				return target{}, errnoOf(err)
			}
		}
		t := target{fd, name, filepath.Join(realOf(fd), name)}
		if !follow {
			return t, 0
		}
		b := make([]byte, maxPath)
		k, e := readlinkat(fd, name, b)
		if e != 0 { // not a link, or not there
			return t, 0
		}
		if from >= 0 {
			syscall.Close(from)
		}
		from, p = fd, string(b[:k])
		if p == "" {
			return target{}, syscall.ENOENT
		}
	}
	return target{}, syscall.ELOOP
}

func readlinkat(dir int, name string, b []byte) (int, syscall.Errno) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0, syscall.EINVAL
	}
	n, _, e := syscall.Syscall6(syscall.SYS_READLINKAT, uintptr(dir), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	return int(n), e
}

func anyHolds(dirs []string, p string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool { return within(p, d) })
}

func (s *supervisor) writable(p string) bool {
	return anyHolds(s.Writable, p) && !anyHolds(s.Protect, p)
}

// attribute runs do on a descriptor of what the call names, if the solver may
// change that file. Without a path the call is about an open descriptor.
func (s *supervisor) attribute(n *notification, dirfd int64, ptr uint64, follow bool, do func(path string) error) syscall.Errno {
	var fd int
	if ptr == 0 {
		var err error
		if fd, err = syscall.Open("/proc/"+strconv.Itoa(int(n.PID))+"/fd/"+strconv.FormatInt(dirfd, 10), oPath|syscall.O_CLOEXEC, 0); err != nil {
			return syscall.EBADF
		}
		if !s.valid(n) {
			syscall.Close(fd)
			return syscall.ESRCH
		}
	} else {
		t, e := s.resolve(n, dirfd, ptr, follow)
		if e != 0 {
			return e
		}
		fd, e = t.file(oPath)
		syscall.Close(t.dir)
		if e != 0 {
			return e
		}
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return errnoOf(err)
	}
	if st.Nlink > 0 && !s.writable(realOf(fd)) {
		return syscall.EPERM
	}
	if st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
		return syscall.EOPNOTSUPP
	}
	return errnoOf(do("/proc/self/fd/" + strconv.Itoa(fd)))
}

func (s *supervisor) chmod(n *notification, dirfd int64, ptr uint64, follow bool, mode uint64) syscall.Errno {
	return s.attribute(n, dirfd, ptr, follow, func(p string) error { return syscall.Chmod(p, uint32(mode&0o7777)) })
}

// times sets access and change times given in units of 1/scale second.
func (s *supervisor) times(n *notification, dirfd int64, ptr uint64, follow bool, at uint64, scale int64) syscall.Errno {
	const now, omit = 1<<30 - 1, 1<<30 - 2
	ts := [2]syscall.Timespec{{Nsec: now}, {Nsec: now}}
	if at != 0 {
		var v [4]int64
		b := unsafe.Slice((*byte)(unsafe.Pointer(&v)), 32)
		if scale == 1 {
			b = b[:16]
		}
		if k, e := s.memory(n, at, b); e != 0 {
			return e
		} else if k < len(b) {
			return syscall.EFAULT
		}
		switch scale {
		case 1:
			ts = [2]syscall.Timespec{{Sec: v[0]}, {Sec: v[1]}}
		case 1000:
			ts = [2]syscall.Timespec{{Sec: v[0], Nsec: v[1] * 1000}, {Sec: v[2], Nsec: v[3] * 1000}}
		default:
			ts = [2]syscall.Timespec{{Sec: v[0], Nsec: v[1]}, {Sec: v[2], Nsec: v[3]}}
		}
	}
	return s.attribute(n, dirfd, ptr, follow, func(p string) error {
		b, err := syscall.BytePtrFromString(p)
		if err != nil {
			return err
		}
		cwd := int64(atCwd)
		if _, _, e := syscall.Syscall6(syscall.SYS_UTIMENSAT, uintptr(cwd), uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(&ts)), 0, 0, 0); e != 0 {
			return e
		}
		return nil
	})
}

// change runs do if the call names something in a folder whose changes the
// monitor makes. Anything else is Landlock's to judge.
func (s *supervisor) change(n *notification, dirfd int64, ptr uint64, follow bool, do func(target) syscall.Errno) syscall.Errno {
	t, e := s.resolve(n, dirfd, ptr, follow)
	if e != 0 {
		return passOn
	}
	defer syscall.Close(t.dir)
	if !anyHolds(s.Changes, t.real) {
		return passOn
	}
	if e := s.may(t.real); e != 0 {
		return e
	}
	return do(t)
}

// may answers like a read-only mount where p is protected.
func (s *supervisor) may(p string) syscall.Errno {
	if anyHolds(s.Protect, p) {
		return syscall.EROFS
	}
	return 0
}

// away also refuses to take away a folder around something protected.
func (s *supervisor) away(p string) syscall.Errno {
	for _, d := range slices.Concat(s.Protect, s.Changes) {
		if within(d, p) {
			return syscall.EBUSY
		}
	}
	return s.may(p)
}

func (s *supervisor) umask(n *notification) uint32 {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(int(n.PID)) + "/status")
	if _, rest, ok := strings.Cut(string(b), "\nUmask:\t"); ok {
		line, _, _ := strings.Cut(rest, "\n")
		if v, err := strconv.ParseUint(line, 8, 32); err == nil {
			return uint32(v)
		}
	}
	return 0o077
}

func (s *supervisor) open(n *notification, dirfd int64, ptr, flags, mode uint64) syscall.Errno {
	fl := int(uint32(flags))
	follow := fl&syscall.O_NOFOLLOW == 0 && fl&(syscall.O_CREAT|syscall.O_EXCL) != syscall.O_CREAT|syscall.O_EXCL
	if fl&oPath != 0 {
		return passOn
	}
	if fl&tmpfileFlag != 0 {
		if e := s.nameless(n, dirfd, ptr, fl, mode); e != passOn {
			return e
		}
	}
	return s.change(n, dirfd, ptr, follow, func(t target) syscall.Errno {
		if fd, e := t.file(oPath); e == 0 {
			var st syscall.Stat_t
			_ = syscall.Fstat(fd, &st)
			syscall.Close(fd)
			if k := st.Mode & syscall.S_IFMT; k != syscall.S_IFREG && k != syscall.S_IFDIR && k != syscall.S_IFLNK {
				return syscall.ENXIO // opening a pipe could block the monitor
			}
		}
		fd, err := syscall.Openat(t.dir, t.name, fl|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, uint32(mode)&0o7777&^s.umask(n))
		if err != nil {
			return errnoOf(err)
		}
		defer syscall.Close(fd)
		return s.give(n, fd, fl)
	})
}

// give answers a call with a descriptor of the monitor's.
func (s *supervisor) give(n *notification, fd, flags int) syscall.Errno {
	a := addFD{ID: n.ID, Flags: 2, Src: uint32(fd), NewFlags: uint32(flags & syscall.O_CLOEXEC)} // 2: and answer with its number
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(s.fd), ioctlAddFD, uintptr(unsafe.Pointer(&a))); e != 0 {
		return e
	}
	return errAnswered
}

// nameless puts the files that the C library's tmpfile makes in /tmp, whatever
// TMPDIR says, into the program's own temporary folder.
func (s *supervisor) nameless(n *notification, dirfd int64, ptr uint64, flags int, mode uint64) syscall.Errno {
	t, e := s.resolve(n, dirfd, ptr, true)
	if e != 0 {
		return e
	}
	syscall.Close(t.dir)
	if t.real != "/tmp" && t.real != "/var/tmp" {
		return passOn
	}
	fd, err := syscall.Open(s.Tmp, flags|syscall.O_CLOEXEC, uint32(mode)&0o7777&^s.umask(n))
	if err != nil { // not every file system can
		name := filepath.Join(s.Tmp, ".nameless-"+strconv.Itoa(s.me))
		if fd, err = syscall.Open(name, flags&^(tmpfileFlag|syscall.O_DIRECTORY)|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600); err != nil {
			return errnoOf(err)
		}
		_ = syscall.Unlink(name)
	}
	defer syscall.Close(fd)
	return s.give(n, fd, flags)
}

func (s *supervisor) mkdir(n *notification, dirfd int64, ptr, mode uint64) syscall.Errno {
	return s.change(n, dirfd, ptr, false, func(t target) syscall.Errno {
		return errnoOf(syscall.Mkdirat(t.dir, t.name, uint32(mode)&0o7777&^s.umask(n)))
	})
}

func (s *supervisor) mknod(n *notification, dirfd int64, ptr, mode uint64) syscall.Errno {
	return s.change(n, dirfd, ptr, false, func(t target) syscall.Errno {
		if k := uint32(mode) & syscall.S_IFMT; k != 0 && k != syscall.S_IFREG && k != syscall.S_IFIFO {
			return syscall.EPERM
		}
		return errnoOf(syscall.Mknodat(t.dir, t.name, uint32(mode)&^s.umask(n), 0))
	})
}

func (s *supervisor) unlink(n *notification, dirfd int64, ptr, flags uint64) syscall.Errno {
	return s.change(n, dirfd, ptr, false, func(t target) syscall.Errno {
		if e := s.away(t.real); e != 0 {
			return e
		}
		p, err := syscall.BytePtrFromString(t.name)
		if err != nil {
			return syscall.EINVAL
		}
		_, _, e := syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(t.dir), uintptr(unsafe.Pointer(p)), uintptr(flags))
		return e
	})
}

func (s *supervisor) symlink(n *notification, text uint64, dirfd int64, ptr uint64) syscall.Errno {
	to, e := s.text(n, text)
	if e != 0 {
		return e
	}
	return s.change(n, dirfd, ptr, false, func(t target) syscall.Errno {
		old, err1 := syscall.BytePtrFromString(to)
		name, err2 := syscall.BytePtrFromString(t.name)
		if err1 != nil || err2 != nil {
			return syscall.EINVAL
		}
		_, _, e := syscall.Syscall(syscall.SYS_SYMLINKAT, uintptr(unsafe.Pointer(old)), uintptr(t.dir), uintptr(unsafe.Pointer(name)))
		return e
	})
}

// pair renames or links from one place to another.
func (s *supervisor) pair(n *notification, fromDir int64, from uint64, toDir int64, to uint64, follow bool, nr uintptr, flags uint64) syscall.Errno {
	a, e := s.resolve(n, fromDir, from, follow)
	if e != 0 {
		return passOn
	}
	defer syscall.Close(a.dir)
	b, e := s.resolve(n, toDir, to, false)
	if e != 0 {
		return passOn
	}
	defer syscall.Close(b.dir)
	if !anyHolds(s.Changes, a.real) && !anyHolds(s.Changes, b.real) {
		return passOn
	}
	for _, t := range []target{a, b} {
		if !anyHolds(s.Writable, t.real) {
			return syscall.EXDEV
		}
		check := s.away
		if nr == nrLinkat {
			check = s.may
		}
		if e := check(t.real); e != 0 {
			return e
		}
	}
	p, err1 := syscall.BytePtrFromString(a.name)
	q, err2 := syscall.BytePtrFromString(b.name)
	if err1 != nil || err2 != nil {
		return syscall.EINVAL
	}
	_, _, e = syscall.Syscall6(nr, uintptr(a.dir), uintptr(unsafe.Pointer(p)), uintptr(b.dir), uintptr(unsafe.Pointer(q)), uintptr(flags), 0)
	return e
}
